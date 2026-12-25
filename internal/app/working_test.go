package app

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// H3 working indicator (agent.working): an ephemeral, room-scoped state that
// starts on a runtime turn and clears on end/error/disconnect/stop without
// writing chat messages. These tests drive the real App event loop with the
// m7 fake runtime and assert the SSE event payloads + read-only projection.

func workingEvents(e *m7Env, after int64) []map[string]any {
	out := []map[string]any{}
	for _, ev := range e.eventsSince(after) {
		if ev.Type != EventAgentWorking {
			continue
		}
		var data map[string]any
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			continue
		}
		out = append(out, data)
	}
	return out
}

// waitWorkingReady waits until the fake runtime's spawn ready event has been
// consumed (agent.status reason=ready), so a later EventReady cannot race a
// test's turn.started and clear it.
func waitWorkingReady(t *testing.T, e *m7Env, after int64, agentID string) {
	t.Helper()
	waitUntil(t, "runtime ready event for "+agentID, func() bool {
		for _, ev := range e.eventsSince(after) {
			if ev.Type != "agent.status" {
				continue
			}
			var data map[string]any
			if json.Unmarshal(ev.Data, &data) != nil {
				continue
			}
			ag, _ := data["agent"].(map[string]any)
			if ag["id"] == agentID && data["reason"] == "ready" {
				return true
			}
		}
		return false
	})
}

func startWorkingLeader(t *testing.T, e *m7Env, name string) (agentID, roomID string) {
	t.Helper()
	agentID, roomID = e.createLeader(name)
	before := e.app.Bus().LastID()
	if _, err := e.app.StartAgent(e.ctx, agentID); err != nil {
		t.Fatalf("start leader %s: %v", name, err)
	}
	waitWorkingReady(t, e, before, agentID)
	return agentID, roomID
}

func workingAgentDetail(t *testing.T, e *m7Env, agentID string) shared.Agent {
	t.Helper()
	detail, err := e.app.GetAgentDetail(e.ctx, agentID)
	if err != nil {
		t.Fatalf("get agent %s detail: %v", agentID, err)
	}
	return detail.Agent
}

func waitWorkingEvent(t *testing.T, e *m7Env, after int64, agentID string, working bool) map[string]any {
	t.Helper()
	waitUntil(t, fmt.Sprintf("agent.working=%v for %s", working, agentID), func() bool {
		for _, p := range workingEvents(e, after) {
			if p["agentId"] == agentID && p["working"] == working {
				return true
			}
		}
		return false
	})
	for _, p := range workingEvents(e, after) {
		if p["agentId"] == agentID && p["working"] == working {
			return p
		}
	}
	t.Fatalf("agent.working=%v for %s not found", working, agentID)
	return nil
}

func assertWorkingPayload(t *testing.T, p map[string]any, agentID, name, role, roomID, reason string, working bool) {
	t.Helper()
	if p["agentId"] != agentID {
		t.Fatalf("agent.working agentId = %v, want %s", p["agentId"], agentID)
	}
	if p["agentName"] != name {
		t.Fatalf("agent.working agentName = %v, want %s", p["agentName"], name)
	}
	if p["role"] != role {
		t.Fatalf("agent.working role = %v, want %s", p["role"], role)
	}
	if p["roomId"] != roomID {
		t.Fatalf("agent.working roomId = %v, want %s", p["roomId"], roomID)
	}
	if p["working"] != working {
		t.Fatalf("agent.working working = %v, want %v", p["working"], working)
	}
	if p["reason"] != reason {
		t.Fatalf("agent.working reason = %v, want %s", p["reason"], reason)
	}
	if at, _ := p["at"].(string); at == "" {
		t.Fatalf("agent.working at is empty: %v", p)
	}
	if since, _ := p["since"].(string); since == "" {
		t.Fatalf("agent.working since is empty: %v", p)
	}
}

func TestWorkingLifecycleStartDedupeFinish(t *testing.T) {
	e := newM7Env(t)
	leaderID, leaderRoom := startWorkingLeader(t, e, "Leader Working")
	before := e.app.Bus().LastID()

	// Turn starts → one agent.working working=true scoped to the current site.
	e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID, TurnID: "turn-1"}
	start := waitWorkingEvent(t, e, before, leaderID, true)
	assertWorkingPayload(t, start, leaderID, "Leader Working", shared.RoleLeader, leaderRoom, "turn.started", true)

	// Read-only projection for reload/API consumers carries the same state.
	ag := workingAgentDetail(t, e, leaderID)
	if ag.Status != shared.AgentRunning || !ag.Working || ag.WorkingRoomID != leaderRoom || ag.WorkingSince == "" {
		t.Fatalf("detail while working = status:%q working:%v room:%q since:%q", ag.Status, ag.Working, ag.WorkingRoomID, ag.WorkingSince)
	}
	// The indicator never writes a chat message or a new room.
	if latest, _ := e.store.LatestSeq(e.ctx, leaderRoom, ""); latest != 0 {
		t.Fatalf("latestSeq after working start = %d, want 0 (indicator must not persist)", latest)
	}

	// Repeated turn.started / status:running for the same (agent, room) are
	// deduplicated: no duplicate SSE event, no duplicate indicator.
	dupBefore := e.app.Bus().LastID()
	e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID, TurnID: "turn-1-dup"}
	e.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: leaderID, Status: "running"}
	waitUntil(t, "duplicate start/status processed", func() bool {
		return workingAgentDetail(t, e, leaderID).Status == shared.AgentRunning
	})
	time.Sleep(50 * time.Millisecond)
	if got := workingEvents(e, dupBefore); len(got) != 0 {
		t.Fatalf("duplicate start published %d agent.working events: %v", len(got), got)
	}
	starts := 0
	for _, p := range workingEvents(e, before) {
		if p["working"] == true {
			starts++
		}
	}
	if starts != 1 {
		t.Fatalf("agent.working working=true count = %d, want 1", starts)
	}

	// Turn finishes (reply is posted then turn.finished): clear once, with the
	// same room scope. The reply path itself is covered by room_say tests; the
	// indicator state is owned by the turn lifecycle.
	finishBefore := e.app.Bus().LastID()
	e.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID, TurnID: "turn-1", Status: "completed"}
	stop := waitWorkingEvent(t, e, finishBefore, leaderID, false)
	assertWorkingPayload(t, stop, leaderID, "Leader Working", shared.RoleLeader, leaderRoom, "turn.finished", false)
	if stop["since"] != start["since"] {
		t.Fatalf("clear since = %v, want original start since %v", stop["since"], start["since"])
	}
	waitUntil(t, "agent idle after turn.finished", func() bool {
		ag := workingAgentDetail(t, e, leaderID)
		return ag.Status == shared.AgentIdle && !ag.Working && ag.WorkingRoomID == ""
	})

	// A duplicate turn.finished is a no-op and there is still no message row.
	e.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID, TurnID: "turn-1"}
	time.Sleep(50 * time.Millisecond)
	if got := workingEvents(e, finishBefore); len(got) != 1 {
		t.Fatalf("duplicate turn.finished published %d agent.working events: %v", len(got), got)
	}
	if latest, _ := e.store.LatestSeq(e.ctx, leaderRoom, ""); latest != 0 {
		t.Fatalf("latestSeq after working clear = %d, want 0 (indicator must not persist)", latest)
	}
}

func TestWorkingClearsOnErrorStatusFatalReadyDisconnect(t *testing.T) {
	cases := []struct {
		name       string
		event      runtime.Event
		wantReason string
	}{
		{"turn.error", runtime.Event{Type: runtime.EventStatus, Status: "error"}, "status:error"},
		{"turn.idle", runtime.Event{Type: runtime.EventStatus, Status: "idle"}, "status:idle"},
		{"turn.stalled", runtime.Event{Type: runtime.EventStatus, Status: "stalled"}, "status:stalled"},
		{"turn.disconnected", runtime.Event{Type: runtime.EventStatus, Status: "disconnected"}, "status:disconnected"},
		{"turn.offline", runtime.Event{Type: runtime.EventStatus, Status: "offline"}, "status:offline"},
		{"turn.restarting", runtime.Event{Type: runtime.EventStatus, Status: "restarting"}, "status:restarting"},
		{"turn.ready-status", runtime.Event{Type: runtime.EventStatus, Status: "ready"}, "status:ready"},
		{"fatal", runtime.Event{Type: runtime.EventFatal}, "fatal"},
		{"runtime-ready", runtime.Event{Type: runtime.EventReady}, "ready"},
		{"turn.finished", runtime.Event{Type: runtime.EventTurnFinished, Status: "error"}, "turn.finished"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newM7Env(t)
			leaderID, leaderRoom := startWorkingLeader(t, e, "Leader Clear")

			startBefore := e.app.Bus().LastID()
			e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID, TurnID: "turn-clear"}
			waitWorkingEvent(t, e, startBefore, leaderID, true)

			before := e.app.Bus().LastID()
			ev := tc.event
			ev.AgentID = leaderID
			ev.TurnID = "turn-clear"
			e.rt.events <- ev

			stop := waitWorkingEvent(t, e, before, leaderID, false)
			assertWorkingPayload(t, stop, leaderID, "Leader Clear", shared.RoleLeader, leaderRoom, tc.wantReason, false)
			waitUntil(t, "working projection cleared", func() bool {
				ag := workingAgentDetail(t, e, leaderID)
				return !ag.Working && ag.WorkingRoomID == "" && ag.WorkingSince == ""
			})
			// Exactly one clear event for the active indicator; nothing lingers.
			clears := 0
			for _, p := range workingEvents(e, before) {
				if p["working"] == false {
					clears++
				}
			}
			if clears != 1 {
				t.Fatalf("clear events = %d, want 1", clears)
			}
		})
	}
}

func TestWorkingMultipleAgentsInMeetingRoomIndependent(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := startWorkingLeader(t, e, "Leader Meet")
	leader2ID, _ := startWorkingLeader(t, e, "Leader Meet Two")

	// Boss creates an open meeting with two Leaders → both are sited in the
	// boss-visible meeting room.
	created, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{
		Title: "H3 sync", ParticipantIDs: []string{leaderID, leader2ID},
	})
	if err != nil {
		t.Fatalf("create meeting: %v", err)
	}
	meetingRoom, _ := created["roomId"].(string)
	if meetingRoom == "" {
		t.Fatalf("meeting room missing: %v", created)
	}
	for _, id := range []string{leaderID, leader2ID} {
		if got, _, _, err := e.app.resolveSiteRoomID(e.ctx, e.store, id); err != nil || got != meetingRoom {
			t.Fatalf("site of %s = %q err=%v, want meeting room %s", id, got, err, meetingRoom)
		}
	}

	// Both agents start turns in the same meeting room: each gets its own
	// indicator event (same roomId, independent agentId) and projection.
	before := e.app.Bus().LastID()
	e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID, TurnID: "m-leader"}
	e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leader2ID, TurnID: "m-leader2"}
	leaderStart := waitWorkingEvent(t, e, before, leaderID, true)
	leader2Start := waitWorkingEvent(t, e, before, leader2ID, true)
	assertWorkingPayload(t, leaderStart, leaderID, "Leader Meet", shared.RoleLeader, meetingRoom, "turn.started", true)
	assertWorkingPayload(t, leader2Start, leader2ID, "Leader Meet Two", shared.RoleLeader, meetingRoom, "turn.started", true)
	if got := len(workingEvents(e, before)); got != 2 {
		t.Fatalf("agent.working events for two working agents = %d, want 2: %v", got, workingEvents(e, before))
	}
	for _, id := range []string{leaderID, leader2ID} {
		ag := workingAgentDetail(t, e, id)
		if !ag.Working || ag.WorkingRoomID != meetingRoom || ag.Status != shared.AgentRunning {
			t.Fatalf("agent %s projection = status:%q working:%v room:%q", id, ag.Status, ag.Working, ag.WorkingRoomID)
		}
	}
	if latest, _ := e.store.LatestSeq(e.ctx, meetingRoom, ""); latest != 0 {
		t.Fatalf("meeting latestSeq = %d, want 0 (no indicator message persisted)", latest)
	}

	// Leader 1 finishes first: only it clears; Leader 2 keeps its indicator.
	leaderFinishBefore := e.app.Bus().LastID()
	e.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID, TurnID: "m-leader", Status: "completed"}
	stop := waitWorkingEvent(t, e, leaderFinishBefore, leaderID, false)
	assertWorkingPayload(t, stop, leaderID, "Leader Meet", shared.RoleLeader, meetingRoom, "turn.finished", false)
	waitUntil(t, "leader 1 idle while leader 2 still working", func() bool {
		l := workingAgentDetail(t, e, leaderID)
		l2 := workingAgentDetail(t, e, leader2ID)
		return l.Status == shared.AgentIdle && !l.Working && l2.Status == shared.AgentRunning && l2.Working
	})
	if got := len(workingEvents(e, leaderFinishBefore)); got != 1 {
		t.Fatalf("leader finish events = %d, want 1 (leader 2 must not clear): %v", got, workingEvents(e, leaderFinishBefore))
	}

	// Leader 2 finishes → its own working=false only.
	leader2FinishBefore := e.app.Bus().LastID()
	e.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leader2ID, TurnID: "m-leader2", Status: "completed"}
	stop2 := waitWorkingEvent(t, e, leader2FinishBefore, leader2ID, false)
	assertWorkingPayload(t, stop2, leader2ID, "Leader Meet Two", shared.RoleLeader, meetingRoom, "turn.finished", false)
	waitUntil(t, "leader 2 idle and cleared", func() bool {
		l2 := workingAgentDetail(t, e, leader2ID)
		return l2.Status == shared.AgentIdle && !l2.Working
	})
}

func TestWorkingSiteMoveAndOfficeVisibility(t *testing.T) {
	e := newM7Env(t)
	leaderID, leaderRoom := startWorkingLeader(t, e, "Leader Move")
	beforeNiuma := e.app.Bus().LastID()
	niumaID, officeRoom := e.createNiuma(leaderID, "Niuma Office")
	waitWorkingReady(t, e, beforeNiuma, niumaID)

	// Office/team-room work is boss-visible under T6: agent.working reaches the
	// boss stream and the projection, same visibility as office messages.
	before := e.app.Bus().LastID()
	e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: niumaID, TurnID: "n-office"}
	nStart := waitWorkingEvent(t, e, before, niumaID, true)
	assertWorkingPayload(t, nStart, niumaID, "Niuma Office", shared.RoleNiuma, officeRoom, "turn.started", true)
	waitUntil(t, "niuma running in office", func() bool {
		return workingAgentDetail(t, e, niumaID).Status == shared.AgentRunning
	})
	nag := workingAgentDetail(t, e, niumaID)
	if !nag.Working || nag.WorkingRoomID != officeRoom || nag.WorkingSince == "" {
		t.Fatalf("office working projection = status:%q working=%v room=%q since=%q", nag.Status, nag.Working, nag.WorkingRoomID, nag.WorkingSince)
	}
	rawOffice, _ := json.Marshal(map[string]any{"agentId": niumaID, "roomId": officeRoom, "working": true})
	if !e.app.BossEventVisible(EventAgentWorking, rawOffice) {
		t.Fatalf("BossEventVisible rejected office agent.working")
	}
	rawVisible, _ := json.Marshal(map[string]any{"agentId": niumaID, "roomId": leaderRoom, "working": true})
	if !e.app.BossEventVisible(EventAgentWorking, rawVisible) {
		t.Fatalf("BossEventVisible rejected leader-room agent.working")
	}

	// Leader starts working in its leader room → indicator there.
	startBefore := e.app.Bus().LastID()
	e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID, TurnID: "l-move"}
	start := waitWorkingEvent(t, e, startBefore, leaderID, true)
	assertWorkingPayload(t, start, leaderID, "Leader Move", shared.RoleLeader, leaderRoom, "turn.started", true)
	initialSince, _ := start["since"].(string)

	// Moving into the visible office room moves the indicator there while the
	// turn keeps running (no clear in the old room).
	moveOutBefore := e.app.Bus().LastID()
	if _, err := e.app.RoomEnter(e.ctx, leaderID, officeRoom); err != nil {
		t.Fatalf("leader room_enter office: %v", err)
	}
	moved := waitWorkingEvent(t, e, moveOutBefore, leaderID, true)
	assertWorkingPayload(t, moved, leaderID, "Leader Move", shared.RoleLeader, officeRoom, "site.changed", true)
	if moved["since"] != initialSince {
		t.Fatalf("leader office move since = %v, want turn start since %v", moved["since"], initialSince)
	}
	lag := workingAgentDetail(t, e, leaderID)
	if !lag.Working || lag.WorkingRoomID != officeRoom || lag.Status != shared.AgentRunning {
		t.Fatalf("leader after move to office = status:%q working:%v room:%q", lag.Status, lag.Working, lag.WorkingRoomID)
	}

	// Moving back to another visible room while the turn is still running
	// moves the indicator to the new current site and keeps since.
	moveBackBefore := e.app.Bus().LastID()
	if _, err := e.app.RoomEnter(e.ctx, leaderID, leaderRoom); err != nil {
		t.Fatalf("leader room_enter leader room: %v", err)
	}
	back := waitWorkingEvent(t, e, moveBackBefore, leaderID, true)
	assertWorkingPayload(t, back, leaderID, "Leader Move", shared.RoleLeader, leaderRoom, "site.changed", true)
	if back["since"] != initialSince {
		t.Fatalf("leader move back since = %v, want turn start since %v", back["since"], initialSince)
	}

	// Creating a meeting moves the Leader (working, tracked) into the visible
	// meeting room; Niuma stays fixed in its visible office (indicator kept).
	meetingBefore := e.app.Bus().LastID()
	created, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{
		Title: "Move sync", ParticipantIDs: []string{leaderID, niumaID},
	})
	if err != nil {
		t.Fatalf("create meeting: %v", err)
	}
	meetingRoom, _ := created["roomId"].(string)
	lMoved := waitWorkingEvent(t, e, meetingBefore, leaderID, true)
	assertWorkingPayload(t, lMoved, leaderID, "Leader Move", shared.RoleLeader, meetingRoom, "site.changed", true)
	if lMoved["since"] != initialSince {
		t.Fatalf("leader moved since = %v, want turn start since %v", lMoved["since"], initialSince)
	}
	if got := len(workingEvents(e, meetingBefore)); got != 1 {
		t.Fatalf("meeting site move working events = %d, want 1 (leader only): %v", got, workingEvents(e, meetingBefore))
	}
	if got := e.siteRow(niumaID); got != officeRoom {
		t.Fatalf("niuma site after meeting = %s, want fixed office %s", got, officeRoom)
	}
	if nag := workingAgentDetail(t, e, niumaID); !nag.Working || nag.WorkingRoomID != officeRoom {
		t.Fatalf("niuma meeting working projection = working=%v room=%q, want office %s", nag.Working, nag.WorkingRoomID, officeRoom)
	}

	// Finishing clears the leader; Niuma's turn finish in the visible office
	// emits its own working=false indicator event.
	leaderEndBefore := e.app.Bus().LastID()
	e.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID}
	lStop := waitWorkingEvent(t, e, leaderEndBefore, leaderID, false)
	assertWorkingPayload(t, lStop, leaderID, "Leader Move", shared.RoleLeader, meetingRoom, "turn.finished", false)
	niumaEndBefore := e.app.Bus().LastID()
	e.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: niumaID}
	nStop := waitWorkingEvent(t, e, niumaEndBefore, niumaID, false)
	assertWorkingPayload(t, nStop, niumaID, "Niuma Office", shared.RoleNiuma, officeRoom, "turn.finished", false)
	if got := len(workingEvents(e, niumaEndBefore)); got != 1 {
		t.Fatalf("niuma office turn finish working events = %d, want 1: %v", got, workingEvents(e, niumaEndBefore))
	}
	waitUntil(t, "all working cleared", func() bool {
		return !e.app.agentIsWorking(leaderID) && !e.app.agentIsWorking(niumaID)
	})
}

type stubWorkingNodeConn struct{}

func (stubWorkingNodeConn) Send(context.Context, nodewire.Frame) error { return nil }
func (stubWorkingNodeConn) Close()                                     {}

func TestWorkingClearedOnStopArchiveAndNodeDisconnect(t *testing.T) {
	t.Run("stop", func(t *testing.T) {
		e := newM7Env(t)
		leaderID, leaderRoom := startWorkingLeader(t, e, "Leader Stop")
		startBefore := e.app.Bus().LastID()
		e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID, TurnID: "s1"}
		waitWorkingEvent(t, e, startBefore, leaderID, true)

		before := e.app.Bus().LastID()
		if _, err := e.app.StopAgent(e.ctx, leaderID); err != nil {
			t.Fatalf("stop agent: %v", err)
		}
		stop := waitWorkingEvent(t, e, before, leaderID, false)
		assertWorkingPayload(t, stop, leaderID, "Leader Stop", shared.RoleLeader, leaderRoom, "stopped", false)
		ag := workingAgentDetail(t, e, leaderID)
		if ag.Working || ag.Status != shared.AgentStopped {
			t.Fatalf("after stop: status=%q working=%v", ag.Status, ag.Working)
		}
	})

	t.Run("archive", func(t *testing.T) {
		e := newM7Env(t)
		leaderID, leaderRoom := startWorkingLeader(t, e, "Leader Archive")
		startBefore := e.app.Bus().LastID()
		e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID, TurnID: "a1"}
		waitWorkingEvent(t, e, startBefore, leaderID, true)

		before := e.app.Bus().LastID()
		if _, err := e.app.DeleteAgent(e.ctx, shared.BossMemberID, leaderID); err != nil {
			t.Fatalf("delete/archive agent: %v", err)
		}
		stop := waitWorkingEvent(t, e, before, leaderID, false)
		assertWorkingPayload(t, stop, leaderID, "Leader Archive", shared.RoleLeader, leaderRoom, "deleted", false)
		ag := workingAgentDetail(t, e, leaderID)
		if ag.Working || ag.Status != shared.AgentArchived {
			t.Fatalf("after archive: status=%q working=%v", ag.Status, ag.Working)
		}
	})

	t.Run("node-disconnect", func(t *testing.T) {
		e := newM7Env(t)
		leaderID, leaderRoom := startWorkingLeader(t, e, "Leader Node")
		if err := e.store.UpdateAgentNode(e.ctx, leaderID, "node-h3", nowString()); err != nil {
			t.Fatalf("pin agent node: %v", err)
		}
		startBefore := e.app.Bus().LastID()
		e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID, TurnID: "n1"}
		waitWorkingEvent(t, e, startBefore, leaderID, true)

		conn := stubWorkingNodeConn{}
		e.app.RegisterNodeConnection("node-h3", conn)
		before := e.app.Bus().LastID()
		e.app.UnregisterNodeConnection("node-h3", conn)

		stop := waitWorkingEvent(t, e, before, leaderID, false)
		assertWorkingPayload(t, stop, leaderID, "Leader Node", shared.RoleLeader, leaderRoom, "node.disconnected", false)
		ag := workingAgentDetail(t, e, leaderID)
		if ag.Working || ag.WorkingRoomID != "" {
			t.Fatalf("after node disconnect projection still working: working=%v room=%q", ag.Working, ag.WorkingRoomID)
		}
	})
}

// TestWorkingLateEventsAfterTerminalRejected is the B1 regression: late
// runtime events that lost a race with stop/archive/error must never
// resurrect the indicator in memory, on the SSE stream or in the reload
// projection. A second probe agent's turn.started is queued after the late
// events as a deterministic FIFO barrier through the single runtime-event
// loop.
func TestWorkingLateEventsAfterTerminalRejected(t *testing.T) {
	type lateCase struct {
		name          string
		workingBefore bool
		terminal      func(t *testing.T, e *m7Env, agentID string)
		wantStatus    string
		late          []runtime.Event
	}
	stop := func(t *testing.T, e *m7Env, agentID string) {
		t.Helper()
		if _, err := e.app.StopAgent(e.ctx, agentID); err != nil {
			t.Fatalf("stop agent: %v", err)
		}
	}
	archive := func(t *testing.T, e *m7Env, agentID string) {
		t.Helper()
		if _, err := e.app.DeleteAgent(e.ctx, shared.BossMemberID, agentID); err != nil {
			t.Fatalf("archive agent: %v", err)
		}
	}
	fatal := func(t *testing.T, e *m7Env, agentID string) {
		t.Helper()
		e.rt.events <- runtime.Event{Type: runtime.EventFatal, AgentID: agentID}
		waitUntil(t, "agent error after fatal", func() bool {
			return workingAgentDetail(t, e, agentID).Status == shared.AgentError
		})
	}
	cases := []lateCase{
		{"stop_then_turn.started", false, stop, shared.AgentStopped, []runtime.Event{{Type: runtime.EventTurnStarted}}},
		{"stop_then_status_running", false, stop, shared.AgentStopped, []runtime.Event{{Type: runtime.EventStatus, Status: "running"}}},
		{"stop_while_working_then_turn.started", true, stop, shared.AgentStopped, []runtime.Event{{Type: runtime.EventTurnStarted}}},
		{"stop_while_working_then_status_running", true, stop, shared.AgentStopped, []runtime.Event{{Type: runtime.EventStatus, Status: "running"}}},
		{"archive_then_turn.started", false, archive, shared.AgentArchived, []runtime.Event{{Type: runtime.EventTurnStarted}}},
		{"archive_then_status_running", false, archive, shared.AgentArchived, []runtime.Event{{Type: runtime.EventStatus, Status: "running"}}},
		{"archive_while_working_then_turn.started", true, archive, shared.AgentArchived, []runtime.Event{{Type: runtime.EventTurnStarted}}},
		{"archive_while_working_then_status_running", true, archive, shared.AgentArchived, []runtime.Event{{Type: runtime.EventStatus, Status: "running"}}},
		{"fatal_then_turn.started", false, fatal, shared.AgentError, []runtime.Event{{Type: runtime.EventTurnStarted}}},
		{"fatal_then_status_running", false, fatal, shared.AgentError, []runtime.Event{{Type: runtime.EventStatus, Status: "running"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newM7Env(t)
			targetID, _ := startWorkingLeader(t, e, "Leader Late")
			probeID, _ := startWorkingLeader(t, e, "Leader Probe")
			if tc.workingBefore {
				beforeWork := e.app.Bus().LastID()
				e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: targetID, TurnID: "pre"}
				waitWorkingEvent(t, e, beforeWork, targetID, true)
			}
			tc.terminal(t, e, targetID)
			waitUntil(t, "terminal status persisted", func() bool {
				return workingAgentDetail(t, e, targetID).Status == tc.wantStatus
			})
			waitUntil(t, "terminal cleared working state", func() bool {
				return !e.app.agentIsWorking(targetID)
			})
			beforeLate := e.app.Bus().LastID()
			for _, ev := range tc.late {
				ev.AgentID = targetID
				ev.TurnID = "late"
				e.rt.events <- ev
			}
			// FIFO barrier: the probe turn.started is queued after the late
			// events; its working start proves they were fully processed.
			probeBefore := e.app.Bus().LastID()
			e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: probeID, TurnID: "probe"}
			waitWorkingEvent(t, e, probeBefore, probeID, true)

			for _, p := range workingEvents(e, beforeLate) {
				if p["agentId"] == targetID {
					t.Fatalf("late event for %s produced agent.working: %v", tc.wantStatus, p)
				}
			}
			if e.app.agentIsWorking(targetID) {
				t.Fatalf("late event resurrected in-memory working state for %s", tc.wantStatus)
			}
			ag := workingAgentDetail(t, e, targetID)
			if ag.Status != tc.wantStatus || ag.Working || ag.WorkingRoomID != "" || ag.WorkingSince != "" {
				t.Fatalf("after late event: status=%q working=%v room=%q since=%q; want status=%q and no indicator", ag.Status, ag.Working, ag.WorkingRoomID, ag.WorkingSince, tc.wantStatus)
			}
		})
	}
}

// TestWorkingSiteChangeAfterTerminalRejected covers the
// applyWorkingSiteChanges race deterministically: the terminal DB status and
// the new site are committed while a stale in-memory working entry is still
// tracked (the window before the terminal clear takes workingMu). A visible
// site change must neither move nor restart the indicator for that agent; it
// rejects the non-running row and clears the stale state once.
func TestWorkingSiteChangeAfterTerminalRejected(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status string
	}{
		{"stopped", shared.AgentStopped},
		{"archived", shared.AgentArchived},
		{"error", shared.AgentError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newM7Env(t)
			targetID, targetRoom := startWorkingLeader(t, e, "Leader Race")
			_, otherRoom := e.createLeader("Leader Other")
			if otherRoom == targetRoom {
				t.Fatalf("precondition: rooms should differ")
			}
			startBefore := e.app.Bus().LastID()
			e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: targetID, TurnID: "race"}
			waitWorkingEvent(t, e, startBefore, targetID, true)
			if !e.app.agentIsWorking(targetID) {
				t.Fatalf("precondition: target not tracked working")
			}
			if err := e.store.UpdateAgentStatus(e.ctx, targetID, tc.status, "", nowString()); err != nil {
				t.Fatalf("commit terminal status: %v", err)
			}
			if err := e.store.SetSite(e.ctx, targetID, otherRoom, nowString()); err != nil {
				t.Fatalf("commit new site: %v", err)
			}
			beforeSite := e.app.Bus().LastID()
			e.app.applyWorkingSiteChanges(e.ctx, []SiteChange{{
				AgentID: targetID, Role: shared.RoleLeader,
				PreviousRoomID: targetRoom, CurrentRoomID: otherRoom,
				Reason: SiteReasonRoomEnter,
			}})
			if e.app.agentIsWorking(targetID) {
				t.Fatalf("site change kept/restarted working state for %s agent", tc.status)
			}
			events := workingEvents(e, beforeSite)
			for _, p := range events {
				if p["working"] == true {
					t.Fatalf("site change restarted working=true for %s agent: %v", tc.status, p)
				}
			}
			if len(events) != 1 {
				t.Fatalf("site change clear events = %d, want 1: %v", len(events), events)
			}
			assertWorkingPayload(t, events[0], targetID, "Leader Race", shared.RoleLeader, targetRoom, "site.changed", false)
			ag := workingAgentDetail(t, e, targetID)
			if ag.Status != tc.status || ag.Working || ag.WorkingRoomID != "" || ag.WorkingSince != "" {
				t.Fatalf("after site-change race: status=%q working=%v room=%q since=%q", ag.Status, ag.Working, ag.WorkingRoomID, ag.WorkingSince)
			}
		})
	}
}

// TestWorkingStaysVisibleThroughInterimAck locks the accepted active-turn
// semantics (2026-12-19): an interim visible ack posted by the agent while
// the turn is still running does NOT clear the pill; the final turn.finished
// (normally right after the final reply) does.
func TestWorkingStaysVisibleThroughInterimAck(t *testing.T) {
	e := newM7Env(t)
	leaderID, leaderRoom := startWorkingLeader(t, e, "Leader Ack")
	before := e.app.Bus().LastID()
	e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID, TurnID: "ack"}
	start := waitWorkingEvent(t, e, before, leaderID, true)
	assertWorkingPayload(t, start, leaderID, "Leader Ack", shared.RoleLeader, leaderRoom, "turn.started", true)

	if _, toolErr := e.callTool(leaderID, "room_say", map[string]any{
		"messages": []map[string]any{{"content": []any{"收到，我先复述一下理解，然后开始干活"}}},
	}); toolErr != nil {
		t.Fatalf("interim room_say ack failed: %v", toolErr)
	}
	time.Sleep(60 * time.Millisecond)
	if !e.app.agentIsWorking(leaderID) {
		t.Fatalf("interim ack cleared the working indicator; want active-turn semantics")
	}
	ag := workingAgentDetail(t, e, leaderID)
	if !ag.Working || ag.WorkingRoomID != leaderRoom || ag.Status != shared.AgentRunning {
		t.Fatalf("after interim ack: status=%q working=%v room=%q", ag.Status, ag.Working, ag.WorkingRoomID)
	}
	clears := 0
	for _, p := range workingEvents(e, before) {
		if p["working"] == false {
			clears++
		}
	}
	if clears != 0 {
		t.Fatalf("interim ack emitted %d working=false events, want 0", clears)
	}
	// The ack is an ordinary chat message; the indicator itself never wrote one.
	if latest, _ := e.store.LatestSeq(e.ctx, leaderRoom, ""); latest != 1 {
		t.Fatalf("latestSeq after interim ack = %d, want 1 (the ack only)", latest)
	}

	finishBefore := e.app.Bus().LastID()
	e.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID, TurnID: "ack"}
	stop := waitWorkingEvent(t, e, finishBefore, leaderID, false)
	assertWorkingPayload(t, stop, leaderID, "Leader Ack", shared.RoleLeader, leaderRoom, "turn.finished", false)
	waitUntil(t, "idle and cleared after turn.finished", func() bool {
		ag := workingAgentDetail(t, e, leaderID)
		return ag.Status == shared.AgentIdle && !ag.Working
	})
}
