package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

// #97 W2: cross-agent upstream incident aggregation.
//
// An upstream outage (503 / no healthy upstream) usually hits every agent that
// shares the same node + provider + model at once. Per-agent agent.error
// notices would then flood the CoS (alpha.12: 38 notices for 12 agents). Once
// >= upstreamIncidentMinAgents agents in the same group have an unresolved
// upstream_unavailable episode inside upstreamIncidentWindow, their notices
// collapse into one aggregated upstream incident notice per recipient (window
// rate-limited), and the read-only impact surface is exposed through
// agent_list's "upstreamIncidents" field. The durable episodes themselves
// (agent_error_events, agent.lastError*) stay untouched.
//
// A lone upstream_unavailable episode holds its per-agent notice for
// upstreamIncidentDebounce: when another agent of the same group fails inside
// that debounce the held notice is folded into the single aggregated incident
// notice; otherwise it flushes as the normal per-agent notice. That keeps a
// genuinely single-agent upstream failure at one notice while a burst becomes
// exactly one incident notice.
//
// The knobs are package vars so tests can shrink the window/threshold.
var (
	upstreamIncidentWindow    = 10 * time.Minute
	upstreamIncidentMinAgents = 2
	upstreamIncidentDebounce  = 2 * time.Second
	// upstreamIncidentNow is the clock seam for the incident window.
	upstreamIncidentNow = func() time.Time { return time.Now().UTC() }
)

// upstreamIncidentAgent is one affected agent in an upstream incident group.
type upstreamIncidentAgent struct {
	AgentID   string
	AgentName string
	Role      string
	LeaderID  string
	Status    string
	Runtime   string
	At        string
	Message   string
}

// upstreamIncident is one node + provider + model upstream outage group.
type upstreamIncident struct {
	Key      string
	NodeID   string
	NodeName string
	Provider string
	Model    string
	Runtimes []string
	Agents   []upstreamIncidentAgent
	FirstAt  time.Time
	LastAt   time.Time
}

// upstreamIncidentRecipient is one notice recipient for an aggregated
// upstream incident notice.
type upstreamIncidentRecipient struct {
	ID   string
	Role string
}

// upstreamIncidentDeferredNotice is one upstream_unavailable episode whose
// per-agent notice is held during the debounce.
type upstreamIncidentDeferredNotice struct {
	Agent shared.Agent
	Event shared.AgentErrorEvent
}

// upstreamIncidentDebounce holds the deferred per-agent notices of one
// node+provider+model group plus the timer that flushes them.
type upstreamIncidentDeferredGroup struct {
	Entries []upstreamIncidentDeferredNotice
	Timer   *time.Timer
}

// upstreamIncidentGroup returns the aggregation identity of an agent's
// upstream_unavailable episode: node + effective provider + model.
func (a *App) upstreamIncidentGroup(ctx context.Context, agent shared.Agent, ev shared.AgentErrorEvent) (key, nodeID, provider, model string) {
	var leader *shared.Agent
	if agent.Role == shared.RoleNiuma && agent.LeaderID != "" {
		if l, found, err := a.store.GetAgent(ctx, agent.LeaderID); err == nil && found {
			leader = &l
		}
	}
	provider = strings.TrimSpace(a.effectiveProvider(ctx, agent, leader))
	nodeID = strings.TrimSpace(ev.NodeID)
	if nodeID == "" {
		nodeID = strings.TrimSpace(agent.NodeID)
	}
	model = strings.TrimSpace(ev.Model)
	if model == "" {
		model = strings.TrimSpace(agent.Model)
	}
	return nodeID + "\x00" + provider + "\x00" + model, nodeID, provider, model
}

// activeUpstreamIncidents derives the currently-open upstream incident groups
// from the durable agent_error_events rows (read-only; no schema change). An
// agent counts when its latest episode is an unresolved upstream_unavailable
// inside the rolling window.
func (a *App) activeUpstreamIncidents(ctx context.Context, now time.Time) []upstreamIncident {
	if a == nil || a.store == nil {
		return []upstreamIncident{}
	}
	now = now.UTC()
	agents, err := a.store.ListAgents(ctx)
	if err != nil {
		a.log.Warn("upstream incidents: list agents failed", "error", err)
		return []upstreamIncident{}
	}
	groups := map[string]*upstreamIncident{}
	runtimeSets := map[string]map[string]bool{}
	for _, ag := range agents {
		if ag.Status == shared.AgentArchived {
			continue
		}
		events, lerr := a.store.ListAgentErrorEvents(ctx, ag.ID, 20)
		if lerr != nil || len(events) == 0 {
			continue
		}
		ev := events[0] // newest first
		if ev.Kind != "upstream_unavailable" || ev.RecoveredAt != "" {
			continue
		}
		at, perr := time.Parse(time.RFC3339, strings.TrimSpace(ev.At))
		if perr != nil {
			continue
		}
		at = at.UTC()
		if at.After(now) {
			at = now // tolerate clock skew between the event writer and this clock
		}
		if now.Sub(at) > upstreamIncidentWindow {
			continue
		}
		key, nodeID, provider, model := a.upstreamIncidentGroup(ctx, ag, ev)
		rt := strings.TrimSpace(ev.Runtime)
		if rt == "" {
			rt = strings.TrimSpace(ag.Runtime)
		}
		g := groups[key]
		if g == nil {
			g = &upstreamIncident{Key: key, NodeID: nodeID, Provider: provider, Model: model, FirstAt: at}
			groups[key] = g
			runtimeSets[key] = map[string]bool{}
		}
		g.Agents = append(g.Agents, upstreamIncidentAgent{
			AgentID: ag.ID, AgentName: ag.Name, Role: ag.Role, LeaderID: ag.LeaderID,
			Status: ag.Status, Runtime: rt, At: ev.At, Message: ev.Message,
		})
		if rt != "" {
			runtimeSets[key][rt] = true
		}
		if at.Before(g.FirstAt) {
			g.FirstAt = at
		}
		if at.After(g.LastAt) {
			g.LastAt = at
		}
	}

	minAgents := upstreamIncidentMinAgents
	if minAgents < 1 {
		minAgents = 1
	}
	out := make([]upstreamIncident, 0, len(groups))
	for key, g := range groups {
		if len(g.Agents) < minAgents {
			continue
		}
		for rt := range runtimeSets[key] {
			g.Runtimes = append(g.Runtimes, rt)
		}
		sort.Strings(g.Runtimes)
		sort.Slice(g.Agents, func(i, j int) bool { return g.Agents[i].AgentID < g.Agents[j].AgentID })
		if g.NodeID != "" {
			if node, found, nerr := a.store.GetNode(ctx, g.NodeID); nerr == nil && found {
				g.NodeName = node.Name
			}
		}
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].FirstAt.Equal(out[j].FirstAt) {
			return out[i].FirstAt.Before(out[j].FirstAt)
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// upstreamIncidentViews renders active incidents as the read-only JSON shape
// exposed by agent_list's "upstreamIncidents" field.
func (a *App) upstreamIncidentViews(ctx context.Context, now time.Time) []map[string]any {
	incidents := a.activeUpstreamIncidents(ctx, now)
	out := make([]map[string]any, 0, len(incidents))
	windowMinutes := int(upstreamIncidentWindow / time.Minute)
	for _, inc := range incidents {
		agents := make([]map[string]any, 0, len(inc.Agents))
		agentIDs := make([]string, 0, len(inc.Agents))
		agentNames := make([]string, 0, len(inc.Agents))
		for _, ag := range inc.Agents {
			agents = append(agents, map[string]any{
				"agentId": ag.AgentID, "agentName": ag.AgentName, "role": ag.Role,
				"status": ag.Status, "runtime": ag.Runtime, "at": ag.At, "message": ag.Message,
			})
			agentIDs = append(agentIDs, ag.AgentID)
			agentNames = append(agentNames, ag.AgentName)
		}
		out = append(out, map[string]any{
			"nodeId": inc.NodeID, "nodeName": inc.NodeName,
			"provider": inc.Provider, "model": inc.Model, "runtimes": inc.Runtimes,
			"windowMinutes": windowMinutes,
			"windowStartAt": now.UTC().Add(-upstreamIncidentWindow).Format(time.RFC3339),
			"firstAt":       inc.FirstAt.UTC().Format(time.RFC3339),
			"lastAt":        inc.LastAt.UTC().Format(time.RFC3339),
			"agentCount":    len(inc.Agents),
			"agentIds":      agentIDs,
			"agentNames":    agentNames,
			"agents":        agents,
		})
	}
	return out
}

// claimUpstreamIncidentNotice reports whether an aggregated notice for the
// group+recipient key was already sent inside the current window (rate limit);
// otherwise it claims the slot and returns false.
func (a *App) claimUpstreamIncidentNotice(key string, now time.Time) bool {
	a.upstreamIncidentMu.Lock()
	defer a.upstreamIncidentMu.Unlock()
	if a.upstreamIncidentNoticeAt == nil {
		a.upstreamIncidentNoticeAt = map[string]time.Time{}
	}
	for k, at := range a.upstreamIncidentNoticeAt {
		if now.Sub(at) >= upstreamIncidentWindow {
			delete(a.upstreamIncidentNoticeAt, k)
		}
	}
	if last, ok := a.upstreamIncidentNoticeAt[key]; ok && now.Sub(last) < upstreamIncidentWindow {
		return true
	}
	a.upstreamIncidentNoticeAt[key] = now
	return false
}

// handleUpstreamIncidentNotice folds one upstream_unavailable episode into the
// cross-agent incident path. It always returns true so the caller skips the
// normal per-agent notices:
//   - group at/over threshold (>= upstreamIncidentMinAgents agents with an
//     unresolved upstream_unavailable episode in the window on the same
//     node+provider+model): drop any deferred single notices of the group and
//     send one aggregated incident notice per recipient (window rate-limited);
//   - below threshold: hold this episode's per-agent notice for
//     upstreamIncidentDebounce, then flush it through the normal path unless
//     the group reached the incident threshold meanwhile.
func (a *App) handleUpstreamIncidentNotice(ctx context.Context, agent shared.Agent, ev shared.AgentErrorEvent) bool {
	now := upstreamIncidentNow()
	for _, inc := range a.activeUpstreamIncidents(ctx, now) {
		if !upstreamIncidentHasAgent(inc, ev.AgentID) {
			continue
		}
		a.cancelUpstreamIncidentDeferred(inc.Key)
		a.notifyUpstreamIncident(ctx, inc, ev, now)
		return true
	}
	a.deferUpstreamIncidentNotice(ctx, agent, ev)
	return true
}

func upstreamIncidentHasAgent(inc upstreamIncident, agentID string) bool {
	for _, ag := range inc.Agents {
		if ag.AgentID == agentID {
			return true
		}
	}
	return false
}

// upstreamIncidentRecipients are the notice recipients of one aggregated
// incident: the CoS plus the Leader of every affected Niuma (deduped).
func (a *App) upstreamIncidentRecipients(ctx context.Context, inc upstreamIncident) []upstreamIncidentRecipient {
	out := make([]upstreamIncidentRecipient, 0, 3)
	seen := map[string]bool{}
	if cos, found, err := a.store.GetAgentByRole(ctx, shared.RoleCoS); err == nil && found && cos.Status != shared.AgentArchived {
		seen[cos.ID] = true
		out = append(out, upstreamIncidentRecipient{ID: cos.ID, Role: shared.RoleCoS})
	}
	for _, ag := range inc.Agents {
		if ag.Role != shared.RoleNiuma || ag.LeaderID == "" || seen[ag.LeaderID] {
			continue
		}
		leader, found, err := a.store.GetAgent(ctx, ag.LeaderID)
		if err != nil || !found || leader.Status == shared.AgentArchived {
			continue
		}
		seen[leader.ID] = true
		out = append(out, upstreamIncidentRecipient{ID: leader.ID, Role: shared.RoleLeader})
	}
	return out
}

// notifyUpstreamIncident sends at most one aggregated incident notice per
// recipient per window.
func (a *App) notifyUpstreamIncident(ctx context.Context, inc upstreamIncident, ev shared.AgentErrorEvent, now time.Time) {
	for _, recipient := range a.upstreamIncidentRecipients(ctx, inc) {
		if a.claimUpstreamIncidentNotice(inc.Key+"\x00"+recipient.ID, now) {
			continue
		}
		a.sendUpstreamIncidentNotice(ctx, inc, ev, recipient, now)
	}
}

// agentUpstreamIncidentNoticeHint is the CoS-facing hint for an aggregated
// upstream incident notice (#97 W2).
func agentUpstreamIncidentNoticeHint() string {
	return "上游故障（同一 node/provider/model 多个 agent 同时失败）：不要按「修配置+continue」循环；先用 agent_list 的 upstreamIncidents 看影响面，等待退避后重试一次，或切换 provider/model。"
}

func upstreamIncidentNoticeHint(recipientRole string) string {
	if recipientRole == shared.RoleLeader {
		return agentUpstreamUnavailableNoticeHint(shared.RoleNiuma, shared.RoleLeader)
	}
	return agentUpstreamIncidentNoticeHint()
}

func (a *App) sendUpstreamIncidentNotice(ctx context.Context, inc upstreamIncident, ev shared.AgentErrorEvent, recipient upstreamIncidentRecipient, now time.Time) {
	windowMinutes := int(upstreamIncidentWindow / time.Minute)
	agentNames := make([]string, 0, len(inc.Agents))
	agentIDs := make([]string, 0, len(inc.Agents))
	agents := make([]map[string]any, 0, len(inc.Agents))
	for _, ag := range inc.Agents {
		agentNames = append(agentNames, ag.AgentName)
		agentIDs = append(agentIDs, ag.AgentID)
		agents = append(agents, map[string]any{
			"agentId": ag.AgentID, "agentName": ag.AgentName, "role": ag.Role,
			"status": ag.Status, "runtime": ag.Runtime, "at": ag.At, "message": ag.Message,
		})
	}
	nodeLabel := inc.NodeName
	if nodeLabel == "" {
		nodeLabel = inc.NodeID
	}
	if nodeLabel == "" {
		nodeLabel = "（未设置）"
	}
	providerLabel := inc.Provider
	if providerLabel == "" {
		providerLabel = "（未知）"
	}
	modelLabel := inc.Model
	if modelLabel == "" {
		modelLabel = "（未设置）"
	}
	readable := fmt.Sprintf("上游故障：%d 个 agent 在 %d 分钟内出现 upstream_unavailable（provider=%s model=%s node=%s）：%s",
		len(inc.Agents), windowMinutes, providerLabel, modelLabel, nodeLabel, strings.Join(agentNames, "、"))
	payload := map[string]any{
		"kind":          "upstream_unavailable",
		"code":          runtime.CodeUpstreamUnavailable,
		"aggregated":    true,
		"nodeId":        inc.NodeID,
		"nodeName":      inc.NodeName,
		"provider":      inc.Provider,
		"model":         inc.Model,
		"runtimes":      inc.Runtimes,
		"windowMinutes": windowMinutes,
		"windowStartAt": now.UTC().Add(-upstreamIncidentWindow).Format(time.RFC3339),
		"firstAt":       inc.FirstAt.UTC().Format(time.RFC3339),
		"lastAt":        inc.LastAt.UTC().Format(time.RFC3339),
		"agentIds":      agentIDs,
		"agentNames":    agentNames,
		"agents":        agents,
		"at":            ev.At,
		"message":       readable,
		"hint":          upstreamIncidentNoticeHint(recipient.Role),
	}
	raw, _ := json.Marshal(payload)
	notice := shared.Notice{
		ID:        id.New("not"),
		AgentID:   recipient.ID,
		Kind:      "agent.error",
		Payload:   raw,
		Priority:  1,
		Status:    shared.NoticePending,
		CreatedAt: ev.At,
	}
	if err := a.store.InsertNotice(ctx, notice); err != nil {
		a.log.Warn("upstream incident notice insert failed", "recipientId", recipient.ID, "error", err)
		return
	}
	if a.dispatcher != nil {
		a.dispatcher.enqueueNotices(recipient.ID)
	}
	a.log.Warn("upstream incident notice aggregated",
		"agents", len(inc.Agents), "provider", inc.Provider, "model", inc.Model,
		"nodeId", inc.NodeID, "recipientId", recipient.ID)
}

// cancelUpstreamIncidentDeferred drops the held single-agent notices of one
// group (they were folded into an aggregated incident notice).
func (a *App) cancelUpstreamIncidentDeferred(key string) {
	a.upstreamIncidentMu.Lock()
	defer a.upstreamIncidentMu.Unlock()
	if d, ok := a.upstreamIncidentDeferred[key]; ok {
		if d.Timer != nil {
			d.Timer.Stop()
		}
		delete(a.upstreamIncidentDeferred, key)
	}
}

// deferUpstreamIncidentNotice holds the per-agent notice of one
// upstream_unavailable episode for upstreamIncidentDebounce.
func (a *App) deferUpstreamIncidentNotice(ctx context.Context, agent shared.Agent, ev shared.AgentErrorEvent) {
	key, _, _, _ := a.upstreamIncidentGroup(ctx, agent, ev)
	entry := upstreamIncidentDeferredNotice{Agent: agent, Event: ev}
	a.upstreamIncidentMu.Lock()
	if a.upstreamIncidentDeferred == nil {
		a.upstreamIncidentDeferred = map[string]*upstreamIncidentDeferredGroup{}
	}
	d := a.upstreamIncidentDeferred[key]
	if d == nil {
		d = &upstreamIncidentDeferredGroup{}
		a.upstreamIncidentDeferred[key] = d
	} else if d.Timer != nil {
		d.Timer.Stop()
	}
	d.Entries = append(d.Entries, entry)
	d.Timer = time.AfterFunc(upstreamIncidentDebounce, func() {
		a.flushUpstreamIncidentDeferred(key)
	})
	a.upstreamIncidentMu.Unlock()
}

// flushUpstreamIncidentDeferred runs when the debounce elapses: each held
// episode that is still unresolved and still below the incident threshold
// sends its normal per-agent notice; episodes already covered by an aggregated
// incident notice are dropped.
func (a *App) flushUpstreamIncidentDeferred(key string) {
	a.upstreamIncidentMu.Lock()
	d := a.upstreamIncidentDeferred[key]
	if d == nil {
		a.upstreamIncidentMu.Unlock()
		return
	}
	entries := d.Entries
	delete(a.upstreamIncidentDeferred, key)
	a.upstreamIncidentMu.Unlock()

	base := context.Background()
	a.mu.Lock()
	if a.ctx != nil {
		base = a.ctx
	}
	a.mu.Unlock()
	if base.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(base, 10*time.Second)
	defer cancel()

	incidents := a.activeUpstreamIncidents(ctx, upstreamIncidentNow())
	for _, entry := range entries {
		folded := false
		for _, inc := range incidents {
			if upstreamIncidentHasAgent(inc, entry.Event.AgentID) {
				folded = true
				break
			}
		}
		if folded {
			continue
		}
		latest, ok, err := a.store.GetLatestAgentErrorEvent(ctx, entry.Agent.ID)
		if err != nil || !ok || latest.RecoveredAt != "" {
			continue
		}
		a.sendAgentErrorPerEpisodeNotices(ctx, entry.Agent, entry.Event)
	}
}
