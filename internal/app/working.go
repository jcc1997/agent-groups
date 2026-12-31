package app

import (
	"context"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// EventAgentWorking is the ephemeral SSE signal behind the H3 in-room
// working/thinking indicator (leader/niuma/cos). It is never persisted
// as a chat message and never creates a room. One event shape covers start
// (working=true), a current-site move while still working (working=true with
// the new roomId) and clear (working=false). Payload:
//
//	{agentId, agentName, role, roomId, working, reason, at, since?}
//
// Only boss-visible rooms are announced (same RoomVisibleToBoss rule as
// messages; T6 opens team/office rooms to the boss).
const EventAgentWorking = "agent.working"

// workingState is the in-memory projection of one active working indicator.
// It is rebuilt from runtime events and never written to storage; a reload
// derives the indicator from GET /agents (running status) + currentRoomId.
type workingState struct {
	RoomID    string
	AgentName string
	Role      string
	Since     string
}

// applyRuntimeWorking maps one normalized runtime event to the working
// projection. Clears always run (even when a status transition was rejected);
// starts are validated against the fresh persisted status inside
// agentWorkingStarted, so a late event can never resurrect a terminal agent.
func (a *App) applyRuntimeWorking(ctx context.Context, ev runtime.Event) {
	switch ev.Type {
	case runtime.EventTurnStarted:
		a.agentWorkingStarted(ctx, ev.AgentID, string(ev.Type))
	case runtime.EventTurnFinished:
		a.agentWorkingStopped(ev.AgentID, string(ev.Type))
	case runtime.EventReady, runtime.EventFatal:
		a.agentWorkingStopped(ev.AgentID, string(ev.Type))
	case runtime.EventStatus:
		if isWorkingRuntimeStatus(ev.Status) {
			a.agentWorkingStarted(ctx, ev.AgentID, "status:"+ev.Status)
			return
		}
		reason := "status"
		if status := strings.TrimSpace(ev.Status); status != "" {
			reason = "status:" + status
		}
		a.agentWorkingStopped(ev.AgentID, reason)
	}
}

// isWorkingRuntimeStatus reports whether a normalized runtime status event
// means "a turn is running" (not a streaming signal; no token-level state).
func isWorkingRuntimeStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "active":
		return true
	}
	return false
}

// agentWorkingStarted marks the agent as working in its current site room and
// emits agent.working when the (agent, room) pair changed. Repeated turn/status
// signals for the same room are deduplicated so SSE consumers never see
// duplicate indicators.
//
// Only a live running row may be announced. The persisted row is re-read while
// holding workingMu: terminal transitions (stop/archive/delete, error, fatal)
// commit the DB status first and then clear through agentWorkingStopped (which
// takes the same mutex), so a late turn.started / status:running event either
// observes the terminal row here and is rejected, or its insert is removed by
// that clear. This also closes the stop-vs-site-change race in
// applyWorkingSiteChanges (previously a tracked entry skipped the status check).
func (a *App) agentWorkingStarted(ctx context.Context, agentID, reason string) {
	if agentID == "" || agentID == shared.BossMemberID {
		return
	}
	roomID, _, ok, serr := a.resolveSiteRoomID(ctx, a.store, agentID)
	if serr != nil || !ok || roomID == "" {
		return
	}
	visible, verr := a.RoomVisibleToBoss(ctx, roomID)
	if verr != nil || !visible {
		// Not boss-visible (missing/unreadable room): keep indicators hidden,
		// and clear any stale indicator from an earlier visible room.
		a.agentWorkingStopped(agentID, reason)
		return
	}
	now := nowString()
	a.workingMu.Lock()
	// Authoritative liveness check under the same lock as the map mutation:
	// never start/restart from stopped, archived, error or any other non-running
	// state, even if the runtime keeps emitting late events for that agent.
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		a.workingMu.Unlock()
		return
	}
	if !found || agent.Status != shared.AgentRunning {
		a.workingMu.Unlock()
		// Clear any stale entry left by a losing race (no-op when untracked).
		a.agentWorkingStopped(agentID, reason)
		return
	}
	prev, existed := a.working[agentID]
	if existed && prev.RoomID == roomID {
		a.workingMu.Unlock()
		return
	}
	since := now
	if existed && prev.Since != "" {
		since = prev.Since
	}
	st := workingState{RoomID: roomID, AgentName: agent.Name, Role: agent.Role, Since: since}
	if a.working == nil {
		a.working = map[string]workingState{}
	}
	a.working[agentID] = st
	a.workingMu.Unlock()
	a.publishWorking(agentID, st, true, reason, now)
	a.log.Info("agent working state", "event", EventAgentWorking, "agentId", agentID,
		"agentName", st.AgentName, "role", st.Role, "roomId", st.RoomID, "working", true, "reason", reason)
}

// agentWorkingStopped clears the in-memory working state and emits one
// agent.working working=false event. It is a no-op when the agent was not
// announced working (e.g. it only worked in a non-visible room).
func (a *App) agentWorkingStopped(agentID, reason string) {
	if agentID == "" || agentID == shared.BossMemberID {
		return
	}
	a.workingMu.Lock()
	st, ok := a.working[agentID]
	if ok {
		delete(a.working, agentID)
	}
	a.workingMu.Unlock()
	if !ok {
		return
	}
	now := nowString()
	a.publishWorking(agentID, st, false, reason, now)
	a.log.Info("agent working state", "event", EventAgentWorking, "agentId", agentID,
		"agentName", st.AgentName, "role", st.Role, "roomId", st.RoomID, "working", false, "reason", reason)
}

// agentIsWorking reports whether the agent currently has an announced
// indicator (used by site-move reconciliation).
func (a *App) agentIsWorking(agentID string) bool {
	a.workingMu.Lock()
	defer a.workingMu.Unlock()
	_, ok := a.working[agentID]
	return ok
}

// workingProjection returns the read-only H3 projection for decorateAgent:
// whether the agent has an announced (boss-visible) working indicator, its
// current room and turn start time. Reload/API consumers use this instead of
// inferring from persisted status, so a cleared/errored/disconnected turn can
// never resurrect a stale pill from an old "running" status row.
func (a *App) workingProjection(agentID string) (working bool, roomID, since string) {
	a.workingMu.Lock()
	defer a.workingMu.Unlock()
	st, ok := a.working[agentID]
	if !ok {
		return false, "", ""
	}
	return true, st.RoomID, st.Since
}

// publishWorking emits the single agent.working event shape.
func (a *App) publishWorking(agentID string, st workingState, working bool, reason, at string) {
	payload := map[string]any{
		"agentId":   agentID,
		"agentName": st.AgentName,
		"role":      st.Role,
		"roomId":    st.RoomID,
		"working":   working,
		"reason":    reason,
		"at":        at,
	}
	if st.Since != "" {
		payload["since"] = st.Since
	}
	a.publish(EventAgentWorking, payload)
}

// applyWorkingSiteChanges follows the agent's current site while a turn is
// active: a visible new room moves the indicator (one agent.working working=true
// with the new roomId); moving into a non-visible room or leaving an active
// turn clears it. Called after PublishSiteChanges emits site.changed.
//
// The status check lives inside agentWorkingStarted (under workingMu) rather
// than in a racy pre-check here: a site change arriving after stop/archive
// must not restart an indicator from a stale tracked entry.
func (a *App) applyWorkingSiteChanges(ctx context.Context, changes []SiteChange) {
	for _, c := range changes {
		if c.AgentID == "" || c.AgentID == shared.BossMemberID || c.CurrentRoomID == "" {
			continue
		}
		visible, err := a.RoomVisibleToBoss(ctx, c.CurrentRoomID)
		if err != nil || !visible {
			a.agentWorkingStopped(c.AgentID, "site.changed")
			continue
		}
		a.agentWorkingStarted(ctx, c.AgentID, "site.changed")
	}
}

// clearWorkingForNode clears live indicators for agents placed on a node
// whose WebSocket just disconnected, so a broken transport never leaves a
// stale "working" pill behind. The DB status lifecycle is unchanged (node
// reconnect/hello reconciliation owns that, as before).
func (a *App) clearWorkingForNode(ctx context.Context, nodeID, reason string) {
	if nodeID == "" {
		return
	}
	a.workingMu.Lock()
	ids := make([]string, 0, len(a.working))
	for id := range a.working {
		ids = append(ids, id)
	}
	a.workingMu.Unlock()
	for _, id := range ids {
		ag, found, err := a.store.GetAgent(ctx, id)
		if err != nil || !found || ag.NodeID != nodeID {
			continue
		}
		a.agentWorkingStopped(id, reason)
	}
}

// reconcileHelloWorking rebuilds or clears the ephemeral working projection
// after a node hello (#94). A disconnect clears working; the hello snapshot and
// the reconciled DB row are authoritative. An agent still running with a
// confirmed active turn re-announces working=true; an agent whose turn ended
// (or an old node without active-turn evidence) never gets a false positive,
// and any leftover in-memory indicator is cleared.
func (a *App) reconcileHelloWorking(ctx context.Context, nodeID string, snapshot []nodewire.AgentSnapshot) {
	if nodeID == "" {
		return
	}
	present := make(map[string]nodewire.AgentSnapshot, len(snapshot))
	for _, snap := range snapshot {
		present[snap.AgentID] = snap
	}
	all, err := a.store.ListAgents(ctx)
	if err != nil {
		a.log.Warn("hello working reconcile: list agents failed", "nodeId", nodeID, "error", err)
		return
	}
	for _, ag := range all {
		if ag.NodeID != nodeID {
			continue
		}
		snap, inSnapshot := present[ag.ID]
		if ag.Status == shared.AgentRunning && snapshotTurnActive(snap, inSnapshot) {
			a.agentWorkingStarted(ctx, ag.ID, "node.hello")
			continue
		}
		a.agentWorkingStopped(ag.ID, "node.hello")
	}
}
