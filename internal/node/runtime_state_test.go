package node

import (
	"testing"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime"
)

func testSpec(agentID, sessionID string) runtime.AgentSpec {
	return runtime.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: agentID, Runtime: "opencode", SessionID: sessionID,
			Model: "m", Provider: "p", FollowupQueueMax: 6,
		},
	}
}

// TestAgentRuntimeStateMarkStarted: start success caches the spec, adopts the
// live session, clears any observed turn and advances the revision.
func TestAgentRuntimeStateMarkStarted(t *testing.T) {
	st := &AgentRuntimeState{}
	st.turnActive = true
	st.activeTurnToken = "stale-turn"
	before := st.turnRev

	spec := testSpec("ag", "req-session")
	st.MarkStarted(spec, "live-session")

	if st.processState != nodewire.ProcessStateActive {
		t.Fatalf("processState = %q, want active", st.processState)
	}
	if st.sessionID != "live-session" {
		t.Fatalf("sessionID = %q, want live-session", st.sessionID)
	}
	if !st.hasSpec || st.spec.AgentID != "ag" || st.spec.SessionID != "req-session" {
		t.Fatalf("cached spec = %+v (hasSpec=%v), want the requested spec", st.spec, st.hasSpec)
	}
	if st.turnActive || st.activeTurnToken != "" {
		t.Fatalf("turn not cleared: active=%v token=%q", st.turnActive, st.activeTurnToken)
	}
	if st.turnRev != before+1 {
		t.Fatalf("turnRev = %d, want %d", st.turnRev, before+1)
	}
}

// TestAgentRuntimeStateMarkStopped: stop / revoke / failed-restart all clear
// the turn, keep a non-empty session for resume and advance the revision.
func TestAgentRuntimeStateMarkStopped(t *testing.T) {
	t.Run("adopts reported session", func(t *testing.T) {
		st := &AgentRuntimeState{processState: nodewire.ProcessStateActive, sessionID: "old", turnActive: true, activeTurnToken: "t1", turnRev: 4}
		st.MarkStopped("new")
		if st.processState != nodewire.ProcessStateStopped || st.sessionID != "new" {
			t.Fatalf("state = %q/%q, want stopped/new", st.processState, st.sessionID)
		}
		if st.turnActive || st.activeTurnToken != "" {
			t.Fatalf("turn not cleared: active=%v token=%q", st.turnActive, st.activeTurnToken)
		}
		if st.turnRev != 5 {
			t.Fatalf("turnRev = %d, want 5", st.turnRev)
		}
	})
	t.Run("empty session keeps cached one", func(t *testing.T) {
		st := &AgentRuntimeState{processState: nodewire.ProcessStateActive, sessionID: "kept", turnRev: 1}
		st.MarkStopped("")
		if st.sessionID != "kept" {
			t.Fatalf("sessionID = %q, want kept", st.sessionID)
		}
		if st.processState != nodewire.ProcessStateStopped || st.turnRev != 2 {
			t.Fatalf("state/rev = %q/%d, want stopped/2", st.processState, st.turnRev)
		}
	})
}

// TestAgentRuntimeStateMarkIdleSleeping: only an active agent can sleep.
func TestAgentRuntimeStateMarkIdleSleeping(t *testing.T) {
	cases := []struct {
		name      string
		state     string
		wantApply bool
		wantState string
	}{
		{"active sleeps", nodewire.ProcessStateActive, true, nodewire.ProcessStateSleeping},
		{"sleeping stays", nodewire.ProcessStateSleeping, false, nodewire.ProcessStateSleeping},
		{"stopped stays", nodewire.ProcessStateStopped, false, nodewire.ProcessStateStopped},
		{"unknown stays", "", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &AgentRuntimeState{
				processState: tc.state, sessionID: "s", turnActive: true,
				activeTurnToken: "t", turnRev: 7,
			}
			applied := st.MarkIdleSleeping("s2")
			if applied != tc.wantApply {
				t.Fatalf("applied = %v, want %v", applied, tc.wantApply)
			}
			if st.processState != tc.wantState {
				t.Fatalf("processState = %q, want %q", st.processState, tc.wantState)
			}
			if !tc.wantApply {
				if st.turnActive != true || st.activeTurnToken != "t" || st.turnRev != 7 || st.sessionID != "s" {
					t.Fatalf("rejected sleep mutated state: %+v", st)
				}
				return
			}
			if st.turnActive || st.activeTurnToken != "" {
				t.Fatalf("sleep did not clear turn: active=%v token=%q", st.turnActive, st.activeTurnToken)
			}
			if st.turnRev != 8 || st.sessionID != "s2" {
				t.Fatalf("rev/session = %d/%q, want 8/s2", st.turnRev, st.sessionID)
			}
		})
	}
}

// TestAgentRuntimeStateMarkWoken: the wake stores the resumed spec (with the
// woken session) and makes the agent active again.
func TestAgentRuntimeStateMarkWoken(t *testing.T) {
	st := &AgentRuntimeState{processState: nodewire.ProcessStateSleeping, sessionID: "sess-1", turnRev: 3}
	wakeSpec := testSpec("ag", "sess-1")
	st.MarkWoken(wakeSpec, "sess-2")

	if st.processState != nodewire.ProcessStateActive {
		t.Fatalf("processState = %q, want active", st.processState)
	}
	if st.sessionID != "sess-2" || st.spec.SessionID != "sess-2" {
		t.Fatalf("session/spec.SessionID = %q/%q, want sess-2 on both", st.sessionID, st.spec.SessionID)
	}
	if !st.hasSpec || st.turnRev != 4 {
		t.Fatalf("hasSpec/rev = %v/%d, want true/4", st.hasSpec, st.turnRev)
	}
}

// TestAgentRuntimeStateApplyDelivery covers the deliver transition: session
// adoption, sleeping→active promotion (revision bump) and the seq checkpoint.
func TestAgentRuntimeStateApplyDelivery(t *testing.T) {
	t.Run("missing state becomes active and checkpoints", func(t *testing.T) {
		st := &AgentRuntimeState{}
		state, changed := st.ApplyDelivery("sess-1", 3, "followup", true, "queue-full")
		if state != nodewire.ProcessStateActive || !changed {
			t.Fatalf("state/changed = %q/%v, want active/true", state, changed)
		}
		if st.sessionID != "sess-1" || st.turnRev != 1 {
			t.Fatalf("session/rev = %q/%d, want sess-1/1", st.sessionID, st.turnRev)
		}
		if st.lastAppliedSeq != 3 || st.lastAppliedMode != "followup" ||
			!st.lastAppliedDegraded || st.lastAppliedDegradeReason != "queue-full" {
			t.Fatalf("checkpoint = %d/%q/%v/%q", st.lastAppliedSeq, st.lastAppliedMode,
				st.lastAppliedDegraded, st.lastAppliedDegradeReason)
		}
	})
	t.Run("sleeping wakes", func(t *testing.T) {
		st := &AgentRuntimeState{processState: nodewire.ProcessStateSleeping, sessionID: "s", turnRev: 2}
		state, changed := st.ApplyDelivery("s", 0, "followup", false, "")
		if state != nodewire.ProcessStateActive || !changed || st.turnRev != 3 {
			t.Fatalf("state/changed/rev = %q/%v/%d, want active/true/3", state, changed, st.turnRev)
		}
		if st.lastAppliedSeq != 0 {
			t.Fatalf("seq checkpoint advanced without a seq: %d", st.lastAppliedSeq)
		}
	})
	t.Run("duplicate seq is a no-op", func(t *testing.T) {
		st := &AgentRuntimeState{
			processState: nodewire.ProcessStateActive, sessionID: "s", turnRev: 5,
			lastAppliedSeq: 4, lastAppliedMode: "followup",
		}
		state, changed := st.ApplyDelivery("s", 4, "steer", true, "x")
		if state != nodewire.ProcessStateActive || changed || st.turnRev != 5 {
			t.Fatalf("state/changed/rev = %q/%v/%d, want active/false/5", state, changed, st.turnRev)
		}
		if st.lastAppliedMode != "followup" || st.lastAppliedDegraded || st.lastAppliedDegradeReason != "" {
			t.Fatalf("duplicate seq overwrote checkpoint: %+v", st)
		}
	})
	t.Run("session-only change leaves revision alone", func(t *testing.T) {
		st := &AgentRuntimeState{processState: nodewire.ProcessStateActive, sessionID: "old", turnRev: 6}
		if _, changed := st.ApplyDelivery("new", 0, "followup", false, ""); !changed {
			t.Fatalf("session change not reported")
		}
		if st.sessionID != "new" || st.turnRev != 6 {
			t.Fatalf("session/rev = %q/%d, want new/6", st.sessionID, st.turnRev)
		}
	})
}

// TestAgentRuntimeStateAdoptSession: only a non-empty, different session is
// adopted, and it never advances the revision.
func TestAgentRuntimeStateAdoptSession(t *testing.T) {
	st := &AgentRuntimeState{sessionID: "s", turnRev: 9}
	if st.AdoptSession("") || st.AdoptSession("s") {
		t.Fatalf("empty/same session must not report a change")
	}
	if !st.AdoptSession("s2") || st.sessionID != "s2" || st.turnRev != 9 {
		t.Fatalf("adopt = %q rev=%d, want s2/9", st.sessionID, st.turnRev)
	}
}

// TestAgentRuntimeStateObserveTurnStarted: only an active agent owns turns;
// turnActive flipping notifies, token changes only bump the revision.
func TestAgentRuntimeStateObserveTurnStarted(t *testing.T) {
	t.Run("active agent starts a turn", func(t *testing.T) {
		st := &AgentRuntimeState{processState: nodewire.ProcessStateActive, turnRev: 1}
		eff, flipped, changed := st.ObserveTurnStarted("turn-1")
		if eff != "turn-1" || !flipped || !changed {
			t.Fatalf("effective/flipped/changed = %q/%v/%v, want turn-1/true/true", eff, flipped, changed)
		}
		if !st.turnActive || st.activeTurnToken != "turn-1" || st.turnRev != 2 {
			t.Fatalf("state = active:%v token:%q rev:%d", st.turnActive, st.activeTurnToken, st.turnRev)
		}
		// Same token again: nothing changes, revision stays.
		eff, flipped, changed = st.ObserveTurnStarted("turn-1")
		if eff != "turn-1" || flipped || changed || st.turnRev != 2 {
			t.Fatalf("repeat: %q/%v/%v rev=%d, want no-op", eff, flipped, changed, st.turnRev)
		}
		// A newer turn token: revision advances without re-notifying.
		eff, flipped, changed = st.ObserveTurnStarted("turn-2")
		if eff != "turn-2" || flipped || !changed || st.activeTurnToken != "turn-2" || st.turnRev != 3 {
			t.Fatalf("retoken: %q/%v/%v token=%q rev=%d", eff, flipped, changed, st.activeTurnToken, st.turnRev)
		}
	})
	for _, state := range []string{nodewire.ProcessStateSleeping, nodewire.ProcessStateStopped, ""} {
		t.Run("inactive ("+state+") ignores turn.started", func(t *testing.T) {
			st := &AgentRuntimeState{processState: state, turnRev: 4}
			eff, flipped, changed := st.ObserveTurnStarted("turn-1")
			if eff != "" || flipped || changed {
				t.Fatalf("effective/flipped/changed = %q/%v/%v, want all zero", eff, flipped, changed)
			}
			if st.turnActive || st.activeTurnToken != "" || st.turnRev != 4 {
				t.Fatalf("inactive state was mutated: %+v", st)
			}
		})
	}
}

// TestAgentRuntimeStateClearTurn: finishing/reconciling clears an observed
// turn once and advances the revision; clearing an idle agent is a no-op.
func TestAgentRuntimeStateClearTurn(t *testing.T) {
	st := &AgentRuntimeState{processState: nodewire.ProcessStateActive, turnActive: true, activeTurnToken: "t", turnRev: 2}
	if !st.ClearTurn() {
		t.Fatalf("ClearTurn = false, want true")
	}
	if st.turnActive || st.activeTurnToken != "" || st.turnRev != 3 {
		t.Fatalf("after clear: active=%v token=%q rev=%d", st.turnActive, st.activeTurnToken, st.turnRev)
	}
	if st.ClearTurn() {
		t.Fatalf("second ClearTurn = true, want false")
	}
	if st.turnRev != 3 {
		t.Fatalf("no-op ClearTurn bumped rev: %d", st.turnRev)
	}
}

// TestAgentRuntimeStateViews: the read-only views (nil-safe, TurnToken only
// while active, active-turn known/unknown).
func TestAgentRuntimeStateViews(t *testing.T) {
	t.Run("nil state is unknown, not idle", func(t *testing.T) {
		var st *AgentRuntimeState
		if v := st.View(); v.Present {
			t.Fatalf("nil View = %+v, want Present=false", v)
		}
		if active, token, rev, known := st.ActiveTurn(); active || token != "" || rev != 0 || known {
			t.Fatalf("nil ActiveTurn = %v/%q/%d/%v, want false/\"\"/0/false", active, token, rev, known)
		}
		if st.ProcessState() != "" || st.Session() != "" || st.Revision() != 0 || st.IsActive() || st.IsSleeping() {
			t.Fatalf("nil accessors should be zero")
		}
		if _, ok := st.CachedSpec(); ok {
			t.Fatalf("nil CachedSpec ok = true")
		}
	})

	st := &AgentRuntimeState{
		processState: nodewire.ProcessStateActive, sessionID: "sess", turnActive: true,
		activeTurnToken: "turn-9", turnRev: 11, spec: testSpec("ag", "sess"), hasSpec: true,
		lastAppliedSeq: 5, lastAppliedMode: "steer", lastAppliedDegraded: true,
		lastAppliedDegradeReason: "busy",
	}
	v := st.View()
	if !v.Present || v.SessionID != "sess" || !v.TurnActive || v.TurnToken != "turn-9" || v.TurnRev != 11 ||
		v.ProcessState != nodewire.ProcessStateActive || !v.HasSpec || v.Spec.AgentID != "ag" ||
		v.Spec.SessionID != "sess" || v.LastAppliedSeq != 5 || v.LastAppliedMode != "steer" ||
		!v.LastAppliedDegraded || v.LastAppliedDegradeReason != "busy" {
		t.Fatalf("View() = %+v, want the full projection of the state", v)
	}
	if active, token, rev, known := st.ActiveTurn(); !active || token != "turn-9" || rev != 11 || !known {
		t.Fatalf("ActiveTurn = %v/%q/%d/%v", active, token, rev, known)
	}
	if spec, ok := st.CachedSpec(); !ok || spec.AgentID != "ag" {
		t.Fatalf("CachedSpec = %+v/%v", spec, ok)
	}
	if !st.IsActive() || st.IsSleeping() || st.ProcessState() != nodewire.ProcessStateActive ||
		st.Session() != "sess" || st.Revision() != 11 {
		t.Fatalf("accessors disagree with the state")
	}

	// A non-active state never reports a turn token, even if one is stale.
	st.turnActive = false
	st.activeTurnToken = "stale"
	if v := st.View(); v.TurnActive || v.TurnToken != "" {
		t.Fatalf("idle View leaked turn token: active=%v token=%q", v.TurnActive, v.TurnToken)
	}
	if active, token, _, known := st.ActiveTurn(); active || token != "" || !known {
		t.Fatalf("idle ActiveTurn = %v/%q known=%v, want false/\"\"/true", active, token, known)
	}
}

// TestAgentRuntimeStateLifecycleRevisions walks one agent through the real
// lifecycle and pins the revision sequence the Hub orders observations by.
func TestAgentRuntimeStateLifecycleRevisions(t *testing.T) {
	st := &AgentRuntimeState{}
	rev := func(want int64, step string) {
		t.Helper()
		if st.turnRev != want {
			t.Fatalf("%s: turnRev = %d, want %d", step, st.turnRev, want)
		}
	}
	st.MarkStarted(testSpec("ag", ""), "sess-1")
	rev(1, "start")
	if _, changed := st.ApplyDelivery("sess-1", 1, "followup", false, ""); !changed {
		t.Fatalf("delivery 1 not applied")
	}
	rev(1, "delivery while active does not bump rev")
	if _, flipped, _ := st.ObserveTurnStarted("turn-1"); !flipped {
		t.Fatalf("turn.started not observed")
	}
	rev(2, "turn started")
	if !st.ClearTurn() {
		t.Fatalf("turn.finished not cleared")
	}
	rev(3, "turn finished")
	if !st.MarkIdleSleeping("sess-1") {
		t.Fatalf("idle sleep not applied")
	}
	rev(4, "idle sleep")
	if _, changed := st.ApplyDelivery("sess-1", 2, "followup", false, ""); !changed {
		t.Fatalf("delivery after sleep not applied")
	}
	rev(5, "deliver wake")
	st.MarkStopped("sess-1")
	rev(6, "stop")
	if st.processState != nodewire.ProcessStateStopped || st.sessionID != "sess-1" {
		t.Fatalf("final state = %q/%q, want stopped/sess-1", st.processState, st.sessionID)
	}
}
