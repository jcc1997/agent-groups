package app

import (
	"context"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

// EventAgentWorking is the ephemeral SSE signal behind the H3 in-room
// working/thinking indicator (leader/niuma/secretary). It is never persisted
// as a chat message and never creates a room. One event shape covers start
// (working=true), a current-site move while still working (working=true with
// the new roomId) and clear (working=false). Payload:
//
//	{agentId, agentName, role, roomId, working, reason, at, since?}
//
// Only boss-visible rooms are announced: office rooms stay invisible to the
// boss stream, exactly like their messages.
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
// projection. It runs for every runtime event that reaches the hub, after the
// DB status attempt, so start/clear does not depend on whether the lifecycle
// transition was accepted (e.g. a turn starting while the row is still error).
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
func (a *App) agentWorkingStarted(ctx context.Context, agentID, reason string) {
	if agentID == "" || agentID == shared.BossMemberID {
		return
	}
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil || !found {
		return
	}
	roomID, _, ok, serr := a.resolveSiteRoomID(ctx, a.store, agentID)
	if serr != nil || !ok || roomID == "" {
		return
	}
	visible, verr := a.RoomVisibleToBoss(ctx, roomID)
	if verr != nil || !visible {
		// Office rooms are agent-only: never announce work there. If the agent
		// was announced in a visible room before, clear that stale indicator.
		a.agentWorkingStopped(agentID, reason)
		return
	}
	now := nowString()
	a.workingMu.Lock()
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
// announced working (e.g. it only worked in an office room).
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
		if !a.agentIsWorking(c.AgentID) {
			ag, found, gerr := a.store.GetAgent(ctx, c.AgentID)
			if gerr != nil || !found || ag.Status != shared.AgentRunning {
				a.agentWorkingStopped(c.AgentID, "site.changed")
				continue
			}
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
