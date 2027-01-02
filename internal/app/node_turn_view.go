package app

import (
	"strings"
	"time"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
)

// NodeTurnView is the pure Hub-side view of one agent's node-reported process
// and turn state. It folds every snapshot / event / ack write for one agent
// projection and owns all of the ordering and old-node compatibility rules:
//
//   - a changed BootID resets the view (including "" <-> non-empty, i.e. a
//     new node downgrading to legacy frames or a legacy node upgrading);
//   - a versioned frame (TurnRev > 0) is authoritative over legacy frames and
//     an older TurnRev is rejected;
//   - without TurnRev, TurnSeq/EventSeq are only compared when both sides are
//     positive (an unversioned legacy frame with seq 0 is accepted);
//   - LastAppliedSeq never rolls back (a snapshot that would is discarded);
//   - an explicit stopped/sleeping snapshot clears the turn;
//   - a missing TurnActive report (old node / no evidence) stays unknown.
//
// It holds no lock and never mutates anything else; callers own sequencing.
// Query is the single read entry point consumers use instead of comparing
// TurnRev/TurnSeq/TurnToken/TurnActive themselves.
type NodeTurnView struct {
	BootID                   string
	ProcessState             string
	TurnActive               *bool
	TurnToken                string
	TurnRev                  int64
	TurnSeq                  int64
	LastAppliedSeq           int64
	LastAppliedMode          string
	LastAppliedDegraded      bool
	LastAppliedDegradeReason string
	// LastAckedAt is the receive time of the last successful command ack
	// (outbound positive evidence; zero when none has been observed).
	LastAckedAt time.Time
}

// NodeTurnQuery is the single derived answer consumers need: the active-turn
// fact (known/active/token), the process state, and the freshness reference.
type NodeTurnQuery struct {
	// Known is false when the node never reported TurnActive (old node / no
	// evidence). Callers must treat unknown as not busy and never guess.
	Known        bool
	Active       bool
	Token        string
	ProcessState string
	// FreshAt is the last successful command-ack receive time (zero = none).
	FreshAt time.Time
}

// Query returns the single derived view: active+token+known, processState and
// freshness. Unknown TurnActive yields Known=false and an empty token so stale
// values are never surfaced; an inactive turn never exposes a token.
func (v NodeTurnView) Query() NodeTurnQuery {
	q := NodeTurnQuery{
		ProcessState: strings.TrimSpace(v.ProcessState),
		FreshAt:      v.LastAckedAt,
	}
	if v.TurnActive == nil {
		return q
	}
	q.Known = true
	q.Active = *v.TurnActive
	if q.Active {
		q.Token = strings.TrimSpace(v.TurnToken)
	}
	return q
}

// observeBoot applies the BootID rule: a different boot ID (including a
// legacy "" <-> non-empty transition) drops all ordering state from the old
// node process before the frame is folded in.
func (v *NodeTurnView) observeBoot(bootID string) {
	bootID = strings.TrimSpace(bootID)
	if bootID == v.BootID {
		return
	}
	*v = NodeTurnView{BootID: bootID}
}

// ApplySnapshot folds one full node.agent.snapshot entry into the view and
// reports whether it was applied. A stale snapshot is discarded wholesale
// (returns false, view untouched: no process/applied-seq write, no forced turn
// cleanup). Like a full snapshot replace, an applied snapshot drops ack
// freshness (LastAckedAt) instead of inheriting it.
func (v *NodeTurnView) ApplySnapshot(snap nodewire.AgentSnapshot) bool {
	v.observeBoot(snap.BootID)
	state := strings.TrimSpace(snap.ProcessState)
	isStopSleep := state == nodewire.ProcessStateStopped || state == nodewire.ProcessStateSleeping
	turnRev := snap.TurnRev
	turnSeq := snap.EventSeq
	stale := false
	if v.TurnRev > 0 {
		if turnRev == 0 || turnRev < v.TurnRev {
			stale = true
		} else if turnRev == v.TurnRev && turnSeq < v.TurnSeq {
			stale = true
		}
	} else if v.TurnSeq > 0 && turnSeq > 0 && turnSeq < v.TurnSeq {
		stale = true
	}
	// lastAppliedSeq/mode can advance (deliver ack) without changing
	// TurnRev/EventSeq; an older snapshot must not roll them back.
	if !stale && snap.LastAppliedSeq < v.LastAppliedSeq {
		stale = true
	}
	if stale {
		return false
	}
	turnActive := cloneBoolPtr(snap.TurnActive)
	turnToken := strings.TrimSpace(snap.TurnToken)
	if v.TurnSeq > turnSeq {
		turnSeq = v.TurnSeq
	}
	if turnActive != nil && !*turnActive {
		turnToken = ""
	} else if turnActive != nil && *turnActive && turnToken == "" {
		turnToken = v.TurnToken
	}
	if v.TurnRev > turnRev {
		turnRev = v.TurnRev
	}
	// An explicit stopped/sleeping process clears turn state for a non-stale
	// snapshot; never synthesize/bump TurnRev here.
	if isStopSleep {
		turnActive = boolPtrFlag(false)
		turnToken = ""
	}
	v.ProcessState = snap.ProcessState
	v.LastAppliedSeq = snap.LastAppliedSeq
	v.LastAppliedMode = strings.TrimSpace(snap.LastAppliedMode)
	v.LastAppliedDegraded = snap.LastAppliedDegraded
	v.LastAppliedDegradeReason = snap.LastAppliedDegradeReason
	v.TurnActive = turnActive
	v.TurnSeq = turnSeq
	v.TurnToken = turnToken
	v.TurnRev = turnRev
	v.LastAckedAt = time.Time{}
	return true
}

// ApplyEvent folds one node.agent.event turn transition (turn.started ->
// active, turn.finished -> inactive) into the view. Events that carry no turn
// evidence (no turn-active type, TurnRev <= 0 and no BootID) are ignored and
// return false; process state and ack freshness are never touched by events.
func (v *NodeTurnView) ApplyEvent(ev nodewire.AgentEvent) bool {
	var active *bool
	switch ev.Type {
	case protocol.EventTurnStarted:
		active = boolPtrFlag(true)
	case protocol.EventTurnFinished:
		active = boolPtrFlag(false)
	}
	bootID := strings.TrimSpace(ev.BootID)
	if active == nil && ev.TurnRev <= 0 && bootID == "" {
		return false
	}
	v.observeBoot(bootID)
	return v.applyTurnActive(active, ev.TurnToken, ev.TurnRev, ev.EventSeq)
}

// ApplyAck folds one successful node.ack into the view and reports whether it
// was applied. Error acks are ignored (false): they never change process or
// turn state. frameType is the acked command kind and only defaults a legacy
// ack's missing ProcessState (start/deliver -> active, stop -> stopped);
// at is the ack receive time recorded as freshness evidence.
func (v *NodeTurnView) ApplyAck(ack nodewire.Ack, frameType string, at time.Time) bool {
	if ack.ErrorCode != "" || ack.Error != "" {
		return false
	}
	v.observeBoot(ack.BootID)
	state := strings.TrimSpace(ack.ProcessState)
	if state == "" {
		switch frameType {
		case nodewire.TypeAgentStart, nodewire.TypeAgentDeliver:
			state = nodewire.ProcessStateActive
		case nodewire.TypeAgentStop:
			state = nodewire.ProcessStateStopped
		}
	}
	if state != "" {
		v.ProcessState = state
	}
	// A successful ack echoes the applied seq (duplicate-seq acks echo the row
	// seq too); checkpoint = max seen, so a lower ack seq never rolls back.
	if ack.Seq > v.LastAppliedSeq {
		v.LastAppliedSeq = ack.Seq
		v.LastAppliedMode = strings.TrimSpace(ack.AppliedMode)
		if ack.Degraded != nil {
			v.LastAppliedDegraded = *ack.Degraded
		}
		v.LastAppliedDegradeReason = ack.DegradeReason
	}
	v.applyTurnActive(ack.TurnActive, ack.TurnToken, ack.TurnRev, ack.EventSeq)
	v.LastAckedAt = at
	return true
}

// applyTurnActive applies one turn-active update with (TurnRev, TurnSeq)
// ordering and returns false when the update was rejected as older. A
// versioned update (rev > 0) is authoritative over legacy frames and accepts
// an equal or newer TurnRev; a versioned projection rejects unversioned
// updates unless they carry a newer EventSeq; a legacy projection orders
// EventSeq only when both sides are positive.
func (v *NodeTurnView) applyTurnActive(active *bool, token string, rev, seq int64) bool {
	if rev > 0 {
		if v.TurnRev > 0 && rev < v.TurnRev {
			return false
		}
		v.TurnRev = rev
		if seq > v.TurnSeq {
			v.TurnSeq = seq
		}
	} else if v.TurnRev > 0 {
		// Unversioned update on a TurnRev projection: only a newer EventSeq
		// can apply; seq=0 is stale.
		if seq == 0 || seq < v.TurnSeq {
			return false
		}
		v.TurnSeq = seq
	} else {
		// Legacy/old-node update: seq=0 carries no ordering evidence and is
		// accepted; positive seq only rejects an older positive seq.
		if seq > 0 && v.TurnSeq > 0 && seq < v.TurnSeq {
			return false
		}
		if seq > v.TurnSeq {
			v.TurnSeq = seq
		}
	}
	if active != nil {
		v.TurnActive = cloneBoolPtr(active)
		if !*active {
			v.TurnToken = ""
		}
	}
	token = strings.TrimSpace(token)
	if token != "" && (v.TurnActive == nil || *v.TurnActive) {
		v.TurnToken = token
	}
	return true
}
