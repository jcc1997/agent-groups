package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

// Durable structured error episodes (#75) and agent.error alerts (PRD 4.12).
//
// Episode semantics:
//   - entering status=error opens one row; duplicate/same-kind+code runtime
//     errors inside the same unresolved episode do not open another row and do
//     not resend alerts;
//   - a different kind or explicit code opens a new row;
//   - attempts starts at 1 for the initial failure and increments by one for
//     every recovery attempt (retry/restart/continue/start/switch_model/reset_session/
//     auto_reconcile);
//   - recovery_action/recovery_result record the latest attempt; a successful
//     recovery fills recovered_at.

const (
	recoveryActionRetry         = "retry"
	recoveryActionRestart       = "restart"
	recoveryActionContinue      = "continue"
	recoveryActionSwitchModel   = "switch_model"
	recoveryActionResetSession  = "reset_session"
	recoveryActionAutoReconcile = "auto_reconcile"

	recoveryResultOK     = "ok"
	recoveryResultFailed = "failed"
)

// recordErrorEpisode records an error entering status=error into the durable
// episode table and sends the per-episode agent.error Notice. It returns the
// episode and whether a new row/alert was created.
func (a *App) recordErrorEpisode(ctx context.Context, agentID, message, code string) (shared.AgentErrorEvent, bool) {
	agentID = strings.TrimSpace(agentID)
	message = strings.TrimSpace(message)
	if agentID == "" {
		return shared.AgentErrorEvent{}, false
	}
	message = truncateRunes(message, maxMessageRunes)
	code = strings.TrimSpace(code)
	kind := classifyLastErrorKind(code)
	at := nowString()

	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil || !found {
		return shared.AgentErrorEvent{}, false
	}
	if latest, ok, lerr := a.store.GetLatestAgentErrorEvent(ctx, agentID); lerr == nil && ok && latest.RecoveredAt == "" {
		if latest.Kind == kind && latest.Code == code {
			return latest, false
		}
	}
	ev := shared.AgentErrorEvent{
		ID:       id.New("err"),
		AgentID:  agentID,
		Role:     agent.Role,
		Runtime:  agent.Runtime,
		Model:    agent.Model,
		NodeID:   agent.NodeID,
		Kind:     kind,
		Code:     code,
		Message:  message,
		At:       at,
		Attempts: 1,
	}
	if err := a.store.InsertAgentErrorEvent(ctx, ev); err != nil {
		a.log.Warn("insert agent error event failed", "agentId", agentID, "error", err)
		return shared.AgentErrorEvent{}, false
	}
	a.sendAgentErrorNotices(ctx, agent, ev)
	return ev, true
}

// recordRecoveryFailure records a failed recovery attempt without opening a
// new episode/Notice while an unresolved episode already exists: the existing
// row is updated to the latest error kind/code/message (attempts/action are
// then recorded by recordRecoveryAttempt). If the agent truly has no open
// episode, it falls back to the normal entry path.
func (a *App) recordRecoveryFailure(ctx context.Context, agentID, message, code string) {
	agentID = strings.TrimSpace(agentID)
	message = strings.TrimSpace(message)
	if agentID == "" {
		return
	}
	message = truncateRunes(message, maxMessageRunes)
	code = strings.TrimSpace(code)
	latest, ok, err := a.store.GetLatestAgentErrorEvent(ctx, agentID)
	if err == nil && ok && latest.RecoveredAt == "" {
		kind := classifyLastErrorKind(code)
		latest.Kind = kind
		latest.Code = code
		latest.Message = message
		latest.At = nowString()
		if agent, found, aerr := a.store.GetAgent(ctx, agentID); aerr == nil && found {
			latest.Runtime = agent.Runtime
			latest.Model = agent.Model
			latest.NodeID = agent.NodeID
		}
		if uerr := a.store.UpdateAgentErrorEvent(ctx, latest); uerr != nil {
			a.log.Warn("update agent error event failed", "agentId", agentID, "eventId", latest.ID, "error", uerr)
		}
		return
	}
	a.recordErrorEpisode(ctx, agentID, message, code)
}

// recordRecoveryAttempt updates the latest unresolved episode with one
// recovery attempt (attempts +1, latest action/result, recovered_at on success).
// It is a no-op when the agent has no unresolved episode.
func (a *App) recordRecoveryAttempt(ctx context.Context, agentID, action, result string, recovered bool) {
	latest, ok, err := a.store.GetLatestAgentErrorEvent(ctx, agentID)
	if err != nil || !ok || latest.RecoveredAt != "" {
		return
	}
	latest.Attempts++
	if strings.TrimSpace(action) != "" {
		latest.RecoveryAction = action
	}
	latest.RecoveryResult = result
	if recovered {
		latest.RecoveredAt = nowString()
	}
	if err := a.store.UpdateAgentErrorEvent(ctx, latest); err != nil {
		a.log.Warn("update agent error event failed", "agentId", agentID, "eventId", latest.ID, "error", err)
	}
}

// agentErrorNoticeHint is the recipient-facing hint on agent.error notices.
// It keeps only the event fact, the management-chain owner and a short skill
// reference (Niuma -> Leader -> CoS); the recovery steps (tools, permissions,
// no skipping levels) live in the role prompts and skills, not here. Payload
// structured fields and the readable message are unchanged.
func agentErrorNoticeHint(targetRole, recipientRole string) string {
	switch {
	case targetRole == shared.RoleNiuma && recipientRole == shared.RoleLeader:
		return "你名下 Niuma 出错。按管理链和 lead-niuma skill 的「Niuma 出错」处理。"
	case targetRole == shared.RoleNiuma && recipientRole == shared.RoleCoS:
		return "已通知它的 Leader 处理。仅在该 Leader 需要协助或无法处理时，按 talk-to-leaders skill 的「Niuma 出错」兜底。"
	case targetRole == shared.RoleLeader && recipientRole == shared.RoleCoS:
		return "按管理链由你处理。见 talk-to-leaders skill 的「Leader 没回 / 出错」。"
	default:
		return "按管理链和你的 skill 处理（Niuma 找 Leader，Leader 找 CoS）。"
	}
}

// agentUpstreamUnavailableNoticeHint is the recipient-facing hint for an
// upstream_unavailable episode (#97). This is an upstream outage, not a config
// mistake: the recipient must not loop on config+continue; inspect the impact
// surface, wait/back off then retry once, or switch provider/model.
func agentUpstreamUnavailableNoticeHint(targetRole, recipientRole string) string {
	switch {
	case targetRole == shared.RoleNiuma && recipientRole == shared.RoleLeader:
		return "上游 503 / 无健康上游，不是你名下 Niuma 的配置问题：不要按「修配置+continue」循环；用 node_list / error-events 看影响面，等待退避后重试一次，或切换 provider/model；持续失败再上报 CoS。"
	case targetRole == shared.RoleNiuma && recipientRole == shared.RoleCoS:
		return "上游 503 / 无健康上游（已通知它的 Leader）：不要按「修配置+continue」循环；用 node_list / error-events 看影响面，等待退避后重试一次，或切换 provider/model；Leader 无法处理时按 talk-to-leaders skill 兜底。"
	case targetRole == shared.RoleLeader && recipientRole == shared.RoleCoS:
		return "上游 503 / 无健康上游，不是配置错误：不要按「修配置+continue」循环；用 node_list / error-events 看影响面，等待退避后重试一次，或切换 provider/model。"
	default:
		return "上游 503 / 无健康上游：不要按「修配置+continue」循环；用 node_list / error-events 看影响面，等待退避后重试一次，或切换 provider/model。"
	}
}

// leaderStatusLabel renders a non-error Leader status for the CoS hint: the
// healthy lifecycle states read as "正常", anything else surfaces verbatim so
// the CoS sees an accurate snapshot (e.g. stopped/archived).
func leaderStatusLabel(status string) string {
	switch status {
	case shared.AgentIdle, shared.AgentRunning, shared.AgentStarting:
		return "正常"
	case "":
		return ""
	default:
		return status
	}
}

// agentErrorNoticeHintLeaderStatus builds the Niuma->CoS agent.error hint with
// the Leader's current status attached:
//   - Leader unknown: the base hint, unchanged;
//   - Leader healthy: the base hint plus a status marker so the CoS knows the
//     management chain is intact;
//   - Leader also in error: tell the CoS it may fall back directly, naming the
//     shared cause when detectable (same node / provider / error class).
//
// The base wording ("已通知它的 Leader ... talk-to-leaders skill 的「Niuma 出错」
// 兜底") is kept in every branch so existing guidance stays intact. Manual CoS
// fallback is stated explicitly; no automatic recovery is implied or enabled.
func agentErrorNoticeHintLeaderStatus(leaderName, leaderStatus string, sameCause bool, causeNote string) string {
	base := agentErrorNoticeHint(shared.RoleNiuma, shared.RoleCoS)
	if leaderStatus == shared.AgentError {
		who := "它的 Leader"
		if leaderName != "" {
			who = "它的 Leader（" + leaderName + "）"
		}
		hint := "已通知" + who + "处理，但该 Leader 当前也 error"
		if sameCause && causeNote != "" {
			hint += "（同因：" + causeNote + "）"
		}
		return hint + "；请 CoS 直接兜底（agent_continue/worker_continue），按 talk-to-leaders skill 的「Niuma 出错」处理。"
	}
	label := leaderStatusLabel(leaderStatus)
	if label == "" {
		return base
	}
	marker := "该 Leader 当前" + label
	if label != "正常" {
		marker = "该 Leader 当前状态 " + label
	}
	return "已通知它的 Leader 处理（" + marker + "）。仅在该 Leader 需要协助或无法处理时，按 talk-to-leaders skill 的「Niuma 出错」兜底。"
}

// effectiveProvider resolves an agent's effective model provider (own config,
// then the Leader's config when a Niuma inherits it). Best-effort: read/decode
// errors yield "" so the hint never depends on config resolution succeeding.
func (a *App) effectiveProvider(ctx context.Context, agent shared.Agent, leader *shared.Agent) string {
	raw, err := a.store.GetAgentConfig(ctx, agent.ID)
	if err != nil {
		return ""
	}
	selfCfg, derr := agents.Decode(raw)
	if derr != nil {
		return ""
	}
	if agent.Role != shared.RoleNiuma {
		return agents.EffectiveLeader(selfCfg).Provider
	}
	var leaderCfg agents.Config
	if leader != nil {
		if lraw, lerr := a.store.GetAgentConfig(ctx, leader.ID); lerr == nil {
			if lc, lderr := agents.Decode(lraw); lderr == nil {
				leaderCfg = lc
			}
		}
	}
	return agents.EffectiveNiuma(leaderCfg, selfCfg).Provider
}

// leaderSharedCauseNote reports a likely common cause between the errored
// Niuma and its errored Leader: the same execution node, the same effective
// model provider, or the same error kind/code from the Leader's open episode.
func (a *App) leaderSharedCauseNote(ctx context.Context, leader, agent shared.Agent, ev shared.AgentErrorEvent) string {
	notes := make([]string, 0, 3)
	if ev.NodeID != "" && leader.NodeID == ev.NodeID {
		notes = append(notes, "同节点")
	}
	if lp := a.effectiveProvider(ctx, leader, nil); lp != "" {
		if np := a.effectiveProvider(ctx, agent, &leader); np == lp {
			notes = append(notes, "同 provider "+lp)
		}
	}
	if latest, ok, err := a.store.GetLatestAgentErrorEvent(ctx, leader.ID); err == nil && ok && latest.RecoveredAt == "" {
		switch {
		case ev.Kind != "" && latest.Kind == ev.Kind:
			notes = append(notes, "同错误类别 "+ev.Kind)
		case ev.Code != "" && latest.Code == ev.Code:
			notes = append(notes, "同错误码 "+ev.Code)
		}
	}
	return strings.Join(notes, "、")
}

// agentErrorNoticeHintForCoS is the Niuma->CoS hint with the Leader's current
// state resolved at notice time. A lookup failure falls back to the base hint.
func (a *App) agentErrorNoticeHintForCoS(ctx context.Context, agent shared.Agent, ev shared.AgentErrorEvent) string {
	base := agentErrorNoticeHint(shared.RoleNiuma, shared.RoleCoS)
	if agent.LeaderID == "" {
		return base
	}
	leader, found, err := a.store.GetAgent(ctx, agent.LeaderID)
	if err != nil || !found {
		return base
	}
	if leader.Status != shared.AgentError {
		return agentErrorNoticeHintLeaderStatus(leader.Name, leader.Status, false, "")
	}
	causeNote := a.leaderSharedCauseNote(ctx, leader, agent, ev)
	return agentErrorNoticeHintLeaderStatus(leader.Name, leader.Status, causeNote != "", causeNote)
}

// agentAffectedNow is the clock used to compute errorForSec on the CoS
// affected-agent list. Package-level seam so tests can pin "now" without
// touching storage.
var agentAffectedNow = func() time.Time { return time.Now().UTC() }

// errorForSeconds reports now-at in whole seconds. A missing or unparseable
// timestamp yields ok=false; a future timestamp clamps to 0.
func errorForSeconds(at string, now time.Time) (int64, bool) {
	at = strings.TrimSpace(at)
	if at == "" {
		return 0, false
	}
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return 0, false
	}
	sec := int64(now.Sub(t).Seconds())
	if sec < 0 {
		sec = 0
	}
	return sec, true
}

// errorEventForAgent returns the agent's current unresolved error episode,
// falling back to the persisted last-error fields when no episode row exists.
func (a *App) errorEventForAgent(ctx context.Context, agent shared.Agent) shared.AgentErrorEvent {
	if latest, ok, err := a.store.GetLatestAgentErrorEvent(ctx, agent.ID); err == nil && ok && latest.RecoveredAt == "" {
		return latest
	}
	return shared.AgentErrorEvent{
		AgentID: agent.ID,
		Role:    agent.Role,
		Runtime: agent.Runtime,
		Model:   agent.Model,
		NodeID:  agent.NodeID,
		Kind:    agent.LastErrorKind,
		Code:    agent.LastErrorCode,
		Message: agent.LastError,
		At:      agent.LastErrorAt,
	}
}

// addAgentErrorRecoveryContext augments the CoS agent_list projection with the
// read-only recovery context for a currently errored agent (Leader + Niuma):
// effective provider, how long it has been in error, its Leader's name/status,
// who the next actor is (waitingOn), and — when a Niuma and its Leader are both
// in error — whether they likely share a cause. Non-error agents are left
// untouched. It never triggers continue/restart/reassign/replay.
func (a *App) addAgentErrorRecoveryContext(ctx context.Context, agent shared.Agent, out map[string]any) {
	if agent.Status != shared.AgentError {
		return
	}
	var leader *shared.Agent
	if agent.LeaderID != "" {
		if l, found, err := a.store.GetAgent(ctx, agent.LeaderID); err == nil && found {
			leader = &l
			out["leaderName"] = l.Name
			out["leaderStatus"] = l.Status
		}
	}
	if p := a.effectiveProvider(ctx, agent, leader); p != "" {
		out["effectiveProvider"] = p
	}
	if sec, ok := errorForSeconds(agent.LastErrorAt, agentAffectedNow()); ok {
		out["errorForSec"] = sec
	}
	switch agent.Role {
	case shared.RoleNiuma:
		leaderError := leader != nil && leader.Status == shared.AgentError
		if agent.LeaderID == "" || leaderError {
			out["waitingOn"] = "cos"
		} else {
			out["waitingOn"] = "leader:" + agent.LeaderID
		}
		if leaderError {
			cause := a.leaderSharedCauseNote(ctx, *leader, agent, a.errorEventForAgent(ctx, agent))
			out["sameCause"] = cause != ""
			if cause != "" {
				out["sameCauseNote"] = "同因：" + cause
			}
		} else {
			out["sameCause"] = false
		}
	case shared.RoleLeader:
		out["waitingOn"] = "cos"
	}
}

// sendAgentErrorNotices sends one durable agent.error Notice per recipient:
//   - niuma error -> its leader + CoS;
//   - leader error -> CoS only;
//   - CoS error -> none (its page reads the agent view/SSE directly).
//
// #97 W2: upstream_unavailable episodes go through the cross-agent incident
// path instead: one aggregated upstream incident notice per recipient (window
// rate-limited), or a briefly held per-agent notice while the episode is
// still a lone failure.
func (a *App) sendAgentErrorNotices(ctx context.Context, agent shared.Agent, ev shared.AgentErrorEvent) {
	if ev.Kind == "upstream_unavailable" {
		a.handleUpstreamIncidentNotice(ctx, agent, ev)
		return
	}
	a.sendAgentErrorPerEpisodeNotices(ctx, agent, ev)
}

// sendAgentErrorPerEpisodeNotices is the per-agent agent.error notice fan-out
// shared by every kind (and by the deferred upstream flush).
func (a *App) sendAgentErrorPerEpisodeNotices(ctx context.Context, agent shared.Agent, ev shared.AgentErrorEvent) {
	recipients := make([]string, 0, 2)
	switch agent.Role {
	case shared.RoleNiuma:
		if agent.LeaderID != "" {
			recipients = append(recipients, agent.LeaderID)
		}
		if cos, found, err := a.store.GetAgentByRole(ctx, shared.RoleCoS); err == nil && found && cos.Status != shared.AgentArchived {
			recipients = append(recipients, cos.ID)
		}
	case shared.RoleLeader:
		if cos, found, err := a.store.GetAgentByRole(ctx, shared.RoleCoS); err == nil && found && cos.Status != shared.AgentArchived {
			recipients = append(recipients, cos.ID)
		}
	default:
		return
	}
	if len(recipients) == 0 {
		return
	}
	nodeName := ""
	if ev.NodeID != "" {
		if node, found, err := a.store.GetNode(ctx, ev.NodeID); err == nil && found {
			nodeName = node.Name
		}
	}
	readable := agent.Name + " 出错了"
	if ev.Kind == "model_unavailable" {
		model := ev.Model
		if model == "" {
			model = "（未设置）"
		}
		readable += "：模型 " + model + " 不可用"
	} else {
		readable += "：错误类别 " + ev.Kind
	}
	if ev.Message != "" {
		readable += "（" + ev.Message + "）"
	}
	seen := map[string]bool{}
	for _, recipientID := range recipients {
		if recipientID == "" || seen[recipientID] || recipientID == agent.ID {
			continue
		}
		seen[recipientID] = true
		role := shared.RoleCoS
		if agent.Role == shared.RoleNiuma && recipientID == agent.LeaderID {
			role = shared.RoleLeader
		}
		// Hint is per-notice (per-recipient): the same episode tells a Leader
		// to handle its Niuma and tells CoS to handle a Leader (or to assist
		// the Leader for a Niuma); steps live in the role prompt/skill.
		hint := agentErrorNoticeHint(agent.Role, role)
		if agent.Role == shared.RoleNiuma && role == shared.RoleCoS {
			hint = a.agentErrorNoticeHintForCoS(ctx, agent, ev)
		}
		if ev.Kind == "upstream_unavailable" {
			hint = agentUpstreamUnavailableNoticeHint(agent.Role, role)
		}
		payload := map[string]any{
			"agentId":   ev.AgentID,
			"agentName": agent.Name,
			"role":      ev.Role,
			"kind":      ev.Kind,
			"code":      ev.Code,
			"model":     ev.Model,
			"runtime":   ev.Runtime,
			"nodeId":    ev.NodeID,
			"nodeName":  nodeName,
			"at":        ev.At,
			"message":   readable,
			"hint":      hint,
		}
		raw, _ := json.Marshal(payload)
		notice := shared.Notice{
			ID:        id.New("not"),
			AgentID:   recipientID,
			Kind:      "agent.error",
			Payload:   raw,
			Priority:  1,
			Status:    shared.NoticePending,
			CreatedAt: ev.At,
		}
		if err := a.store.InsertNotice(ctx, notice); err != nil {
			a.log.Warn("agent.error notice insert failed", "agentId", agent.ID, "recipientId", recipientID, "error", err)
			continue
		}
		if a.dispatcher != nil {
			a.dispatcher.enqueueNotices(recipientID)
		}
	}
}

// ListAgentErrorEvents implements GET /api/v1/agents/{id}/error-events.
func (a *App) ListAgentErrorEvents(ctx context.Context, agentID string, limit int) ([]shared.AgentErrorEvent, error) {
	if _, err := a.loadAgentForAdmin(ctx, agentID); err != nil {
		return nil, err
	}
	events, err := a.store.ListAgentErrorEvents(ctx, agentID, limit)
	if err != nil {
		return nil, internal(err)
	}
	return events, nil
}

// recordSwitchModelAttempt records a PATCH runtime/model change during an
// unresolved error episode (attempts +1, action=switch_model, result ok but not
// yet recovered) and audits from→to. The actual recovery is confirmed by the
// following restart/retry/start.
func (a *App) recordSwitchModelAttempt(ctx context.Context, actorID string, agent shared.Agent, oldRuntime, oldModel, newRuntime, newModel string) {
	latest, ok, err := a.store.GetLatestAgentErrorEvent(ctx, agent.ID)
	if err != nil || !ok || latest.RecoveredAt != "" {
		return
	}
	a.recordRecoveryAttempt(ctx, agent.ID, recoveryActionSwitchModel, recoveryResultOK, false)
	a.audit(ctx, a.store, actorID, "agent.switch_model", agent.ID, map[string]any{
		"from":         map[string]any{"runtime": oldRuntime, "model": oldModel},
		"to":           map[string]any{"runtime": newRuntime, "model": newModel},
		"fromRuntime":  oldRuntime,
		"fromModel":    oldModel,
		"toRuntime":    newRuntime,
		"toModel":      newModel,
		"errorEventId": latest.ID,
		"errorKind":    latest.Kind,
		"errorCode":    latest.Code,
	})
}

// isNonRecoverableCode reports explicit codes that must never be auto
// reconciled even if an event wrongly carries ErrorRecoverable=true.
func isNonRecoverableCode(code string) bool {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case runtime.CodeModelUnavailable, runtime.CodeAuthRequired, "TURN_TIMEOUT_ESCALATED",
		shared.CodeNodeOffline, shared.CodeRuntimeUnavailable, shared.CodeRuntimeConfigRequired,
		runtime.CodeRuntimeNotFound, runtime.CodeRuntimeVersionUnsupported,
		runtime.CodeSpawnFailed, runtime.CodeReadyTimeout:
		return true
	}
	return false
}

// hasUnresolvedErrorEpisode reports whether the latest episode is still open.
func (a *App) hasUnresolvedErrorEpisode(ctx context.Context, agentID string) bool {
	latest, ok, err := a.store.GetLatestAgentErrorEvent(ctx, agentID)
	return err == nil && ok && latest.RecoveredAt == ""
}
