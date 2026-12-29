package app

import (
	"context"
	"encoding/json"
	"strings"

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

// agentErrorNoticeHint is the recipient-facing recovery hint on agent.error
// notices. Recovery is owned by the management chain (Niuma -> Leader ->
// CoS): the hint names only tools the recipient can actually call and the
// correct owner for that role. team-facing recipients only see the CoS role,
// not Boss-level semantics; removed tools such as switch_model/agent_retry are
// never named.
func agentErrorNoticeHint(kind, targetRole, recipientRole string) string {
	modelUnavailable := kind == "model_unavailable"
	rateLimited := kind == "rate_limited"
	switch {
	case targetRole == shared.RoleNiuma && recipientRole == shared.RoleLeader:
		if rateLimited {
			return "你名下 Niuma 遇到限流：先用 worker_list 看它的 lastError；平台不自动重试，可等待、错峰后再用 worker_continue 让它继续；如需换模型，先用 node_list 查看该机器/运行时可用模型，再用 worker_config 修 model（必要时改 runtime/provider），然后 worker_continue 或 worker_restart。要换节点、权限或凭据时找 CoS。"
		}
		if modelUnavailable {
			return "你名下 Niuma 出错：先用 worker_list 看它的 lastError 和配置；模型不可用时先用 node_list 查看该机器/运行时可用模型，再用 worker_config 修 model（必要时改 runtime/provider）；修好后用 worker_continue 让它继续，或用 worker_restart 重启。要换节点、权限或凭据时找 CoS。"
		}
		return "你名下 Niuma 出错：先用 worker_list 看它的 lastError 和配置，用 worker_config 修 model/runtime/provider（模型不可用时先用 node_list 查看该机器/运行时可用模型）；修好后用 worker_continue 让它继续，或用 worker_restart 重启。要换节点、权限或凭据时找 CoS。"
	case targetRole == shared.RoleNiuma && recipientRole == shared.RoleCoS:
		if rateLimited {
			return "已通知它的 Leader 处理：平台不自动重试，Leader 可等待/错峰后用 worker_continue 让它继续，或先用 node_list 看可用模型再用 worker_config 换 model。仅在 Leader 需要换节点/权限/凭据或无法处理时协助：请 CoS 用 agent_get/agent_update 修 model/runtime/provider（必要时用 agent_restart/agent_continue 兜底）；正常链由 Leader 处理 Niuma，worker_* 仅 Leader 可调用。"
		}
		if modelUnavailable {
			return "已通知它的 Leader 处理（查 lastError、用 node_list 看该机器可用模型、修配置后让 Niuma 继续）。仅在 Leader 需要换节点/权限/凭据或无法处理时协助：请 CoS 用 agent_get/agent_update 修 model/runtime/provider（必要时用 agent_restart/agent_continue 兜底），并让 Leader 用 worker_continue 发起继续；正常链由 Leader 处理 Niuma，worker_* 仅 Leader 可调用。"
		}
		return "已通知它的 Leader 处理（查 lastError、修配置后用 worker_continue 让 Niuma 继续或 worker_restart 重启）。仅在 Leader 需要换节点/权限/凭据或无法处理时协助：请 CoS 用 agent_get/agent_update 修 model/runtime/provider（必要时先用 node_list 看可用模型，并用 agent_restart/agent_continue 兜底），并让 Leader 用 worker_continue 发起继续；正常链由 Leader 处理 Niuma，worker_* 仅 Leader 可调用。"
	case targetRole == shared.RoleLeader && recipientRole == shared.RoleCoS:
		if rateLimited {
			return "请 CoS 用 agent_get 看该 Leader 的 lastError；平台不自动重试，可等待/错峰后用 agent_continue 让它继续。如需换模型，先用 node_list 查看该机器/运行时可用模型，再用 agent_update 修 model/runtime/provider，随后 agent_continue 或 agent_restart。"
		}
		if modelUnavailable {
			return "请 CoS 用 agent_get 看该 Leader 的 lastError 和配置；模型不可用时先用 node_list 查看该机器/运行时可用模型，再用 agent_update 修 model（必要时改 runtime/provider）；修好后用 agent_continue 让它继续，或用 agent_restart 重启。"
		}
		return "请 CoS 用 agent_get 看该 Leader 的 lastError 和配置，用 agent_update 修 model/runtime/provider（模型不可用时先用 node_list 查看该机器/运行时可用模型）；修好后用 agent_continue 让它继续，或用 agent_restart 重启。"
	default:
		return "请按管理链处理（Niuma 找 Leader，Leader 找 CoS）：先看 lastError 和配置并修复，再用 restart/continue 恢复。"
	}
}

// sendAgentErrorNotices sends one durable agent.error Notice per recipient:
//   - niuma error -> its leader + CoS;
//   - leader error -> CoS only;
//   - CoS error -> none (its page reads the agent view/SSE directly).
func (a *App) sendAgentErrorNotices(ctx context.Context, agent shared.Agent, ev shared.AgentErrorEvent) {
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
		// to use worker_* on its Niuma and tells CoS to use agent_* for a
		// Leader (or to assist the Leader for a Niuma).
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
			"hint":      agentErrorNoticeHint(ev.Kind, agent.Role, role),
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
